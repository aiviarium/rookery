// Package issuer is Rookery's embedding of Sparrow's sign-in: the built-in
// OpenID Connect issuer that rookery serve serves, with its records in
// Rookery's own SQLite state and its keys sealed with the key that seals
// the state's secrets. It is also the rk.IdentityProvider that
// rookery.accounts manages accounts through.
package issuer

import (
	"cmp"
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/proxyheader"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/signin"
	"github.com/aiviarium/sparrow/signin/sqlitestore"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/seal"
)

// What Rookery gives the sign-in: the one client the programs that sign in
// use, its name on its pages and the prefix of its cookies.
const (
	ClientID     = "rookery-client"
	Brand        = "Rookery"
	CookiePrefix = "rookery"
)

// The roles Rookery declares for its accounts, which the hub sees as the
// groups `admin`, `ops` and `member` of the issuer.
const (
	RoleAdmin  signin.Role = "admin"
	RoleOps    signin.Role = "ops"
	RoleMember signin.Role = "member"
)

// roles are the roles of identity.sign_in.issuer_roles: an administrator
// and an operator are members too, an administrator administers accounts
// and an invite gives member.
var roles = signin.Roles{
	Defs: []signin.RoleDef{
		{Name: RoleAdmin, Groups: []string{"admin", "member"}},
		{Name: RoleOps, Groups: []string{"ops", "member"}},
		{Name: RoleMember, Groups: []string{"member"}},
	},
	Administrator: RoleAdmin,
	Default:       RoleMember,
}

// sealContext binds the sealed signing keys to this use of the key.
const sealContext = "signin"

// Options configure New.
type Options struct {
	// DB is the writer of Rookery's state, in which the sign-in keeps its
	// own tables.
	DB *sql.DB
	// Key seals the sign-in's signing keys.
	Key *seal.Key
	// Audit records the security events the sign-in reports.
	Audit rk.Audit
	// Issuer is the issuer URL, and IssuerID the name the hub gives it.
	Issuer, IssuerID string
	// Redirects are the web addresses besides loopback that the client
	// signs in from.
	Redirects []string
	// NoPasswords turns passwords off: only passkeys sign in.
	NoPasswords bool
	// AdminEmail is the first administrator's e-mail address, which signs
	// in as the login the invite sets does.
	AdminEmail string
	// TrustedProxies may set X-Forwarded-For.
	TrustedProxies []netip.Prefix
	// HSTS is for an issuer with a publicly trusted certificate.
	HSTS bool
	// Front wraps each listener Serve binds, so that connections that are
	// not for the sign-in can be taken off it; nil serves every one.
	Front func(net.Listener) net.Listener
	Log   *slog.Logger
	Now   func() time.Time
}

// Issuer is the running sign-in.
type Issuer struct {
	sign  *signin.Issuer
	front func(net.Listener) net.Listener
	// issuerID is the name the hub gives the issuer.
	issuerID string
	// adminEmail is the first administrator's.
	adminEmail string
	log        *slog.Logger
	now        func() time.Time
	// certWait is how long Serve waits between looks for its certificate
	// (default 5 seconds).
	certWait time.Duration
}

var _ rk.IdentityProvider = (*Issuer)(nil)

// New makes the sign-in's tables when they are missing and the issuer.
func New(ctx context.Context, o Options) (*Issuer, error) {
	if err := sqlitestore.Migrate(ctx, o.DB); err != nil {
		return nil, err
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	s, err := signin.New(ctx, signin.Options{Storage: sqlitestore.Storage{DB: o.DB}, Sealer: sealer{o.Key}, Audit: auditor{o.Audit},
		Issuer: o.Issuer, IssuerID: o.IssuerID, ClientID: ClientID, Brand: Brand, CookiePrefix: CookiePrefix, Roles: roles,
		Passwords: !o.NoPasswords, Redirects: o.Redirects, TrustedProxies: o.TrustedProxies, HSTS: o.HSTS, Now: o.Now, Log: log.With("part", "signin")})
	if err != nil {
		return nil, err
	}
	return &Issuer{sign: s, front: o.Front, issuerID: o.IssuerID, adminEmail: o.AdminEmail, log: log, now: now}, nil
}

// Handler serves the issuer's pages and endpoints.
func (i *Issuer) Handler() http.Handler { return i.sign.Handler() }

// Run does the issuer's background work until ctx ends.
func (i *Issuer) Run(ctx context.Context) error { return i.sign.Run(ctx) }

// sealer seals the sign-in's signing keys with Rookery's key.
type sealer struct{ key *seal.Key }

func (s sealer) Seal(b []byte) ([]byte, error) { return s.key.Seal(b, sealContext), nil }
func (s sealer) Open(b []byte) ([]byte, error) { return s.key.Open(b, sealContext) }

// auditor records the sign-in's events in Rookery's audit.
type auditor struct{ rk.Audit }

func (a auditor) Record(ctx context.Context, e signin.AuditEntry) (uint64, error) {
	r := rk.AuditEntry{Seq: e.Seq, At: e.At, Actor: e.Actor, Via: e.Via, Action: e.Action, Subject: e.Subject, Details: e.Details}
	if e.Outcome != nil {
		r.Outcome = &rk.Failure{Code: e.Outcome.Code, Message: e.Outcome.Message, Reason: e.Outcome.Reason}
	}
	return a.Audit.Record(ctx, r)
}

// Serve serves the issuer over HTTPS on every address, with the
// certificate and key in files, until ctx ends. It binds every address
// first, so a taken port is an error at once, then waits for the files,
// which Let's Encrypt's certificate does not have at the first start, and
// reads them again every hour.
func (i *Issuer) Serve(ctx context.Context, addrs []string, certFile, keyFile string) error {
	var lns []net.Listener
	for _, a := range addrs {
		l, err := net.Listen("tcp", a)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return fmt.Errorf("the sign-in's address %s: %w", a, err)
		}
		// A relayed client's address comes in a PROXY header
		// (rookery.network.relay.relayed_web_source).
		l = proxyheader.Listen(l)
		if i.front != nil {
			l = i.front(l)
		}
		lns = append(lns, l)
	}
	return i.serveOn(ctx, lns, certFile, keyFile)
}

// serveOn serves the issuer on listeners that are bound.
func (i *Issuer) serveOn(ctx context.Context, lns []net.Listener, certFile, keyFile string) error {
	certs, err := i.certs(ctx, certFile, keyFile)
	if err != nil {
		for _, l := range lns {
			_ = l.Close()
		}
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	srv := &http.Server{Handler: i.Handler(), ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{GetCertificate: certs.GetCertificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}}
	var wg sync.WaitGroup
	for _, l := range lns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := srv.ServeTLS(l, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				i.log.Error("the sign-in stopped", "addr", l.Addr().String(), "err", err)
			}
		}()
	}
	for tick := time.NewTicker(time.Hour); ; {
		select {
		case <-tick.C:
			if err := certs.Renew(); err != nil {
				i.log.Warn("the sign-in keeps its certificate: "+err.Error(), "err", err)
			}
			continue
		case <-ctx.Done():
		}
		break
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	wg.Wait()
	return nil
}

// certs reads the certificate and key, and tries again until ctx ends
// when they are not there yet.
func (i *Issuer) certs(ctx context.Context, certFile, keyFile string) (*signin.Certs, error) {
	warned := false
	for {
		c, err := signin.OperatorCerts(certFile, keyFile)
		if err == nil {
			return c, nil
		}
		if !warned {
			i.log.Warn("the sign-in waits for its certificate: "+err.Error(), "err", err)
			warned = true
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(cmp.Or(i.certWait, 5*time.Second)):
		}
	}
}

// id is the account whose subject is given: its id in hex, or the subject
// it was imported with.
func (i *Issuer) id(subject string) ([16]byte, error) {
	aid, ok := i.sign.AccountOf(names.PersonPrincipal(i.issuerID, subject))
	if !ok {
		return [16]byte{}, fmt.Errorf("%q names no account here: %w", subject, rk.ErrNotFound)
	}
	return aid, nil
}

// wrap puts the sign-in's errors in Rookery's.
func wrap(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, signin.ErrNotFound):
		return fmt.Errorf("%w: %w", rk.ErrNotFound, err)
	case errors.Is(err, signin.ErrInvalid):
		return fmt.Errorf("%w: %w", rk.ErrInvalid, err)
	case errors.Is(err, signin.ErrTaken):
		return fmt.Errorf("%w: %w", rk.ErrExists, err)
	case errors.Is(err, signin.ErrPrecondition):
		return fmt.Errorf("%w: %w", rk.ErrPrecondition, err)
	}
	return err
}

// account is a sign-in account as the facet shows it. An account that is
// not active and has no credential was invited and has not redeemed it.
func (i *Issuer) account(ctx context.Context, a signin.Account) (rk.Account, error) {
	out := rk.Account{Subject: a.Subject(), Name: a.Name, Login: a.Login, Email: a.Email, Role: string(a.Role)}
	switch {
	case a.Active && a.LockedUntil != nil && i.now().Before(*a.LockedUntil):
		out.State = rk.AccountLocked
	case a.Active:
		out.State = rk.AccountActive
	default:
		cs, err := i.sign.Credentials(ctx, a.ID)
		if err != nil {
			return rk.Account{}, err
		}
		out.State = rk.AccountInactive
		if len(cs) == 0 {
			out.State = rk.AccountInitial
		}
	}
	return out, nil
}

// Accounts lists the accounts that were not removed.
func (i *Issuer) Accounts(ctx context.Context, limit int, after string) ([]rk.Account, string, error) {
	as, next, err := i.sign.Accounts(ctx, signin.AccountQuery{IncludeInactive: true, After: after, Limit: limit})
	if err != nil {
		return nil, "", wrap(err)
	}
	out := make([]rk.Account, 0, len(as))
	for _, a := range as {
		if a.Disabled {
			continue
		}
		r, err := i.account(ctx, a)
		if err != nil {
			return nil, "", err
		}
		out = append(out, r)
	}
	return out, next, nil
}

func (i *Issuer) one(ctx context.Context, a signin.Account, err error) (rk.Account, error) {
	if err != nil {
		return rk.Account{}, wrap(err)
	}
	return i.account(ctx, a)
}

// Invite adds a person and makes the link that sets their first
// credential.
func (i *Issuer) Invite(ctx context.Context, in rk.Invite) (rk.Invited, error) {
	inv, err := i.sign.Invite(ctx, signin.Invitation{Name: in.Name, Email: in.Email, Role: signin.Role(in.Role), By: in.By})
	if err != nil {
		return rk.Invited{}, wrap(err)
	}
	a, err := i.account(ctx, inv.Account)
	return rk.Invited{Account: a, Link: rk.Link{URL: inv.Link, Expires: inv.Expires}}, err
}

// SetActive deactivates an account, or lets it sign in again.
func (i *Issuer) SetActive(ctx context.Context, subject string, active bool) (rk.Account, error) {
	aid, err := i.id(subject)
	if err != nil {
		return rk.Account{}, err
	}
	a, err := i.sign.SetActive(ctx, aid, active)
	return i.one(ctx, a, err)
}

// Remove removes an account.
func (i *Issuer) Remove(ctx context.Context, subject string) error {
	aid, err := i.id(subject)
	if err != nil {
		return err
	}
	return wrap(i.sign.Remove(ctx, aid))
}

// Reset ends an account's sessions and makes the link that replaces its
// credentials.
func (i *Issuer) Reset(ctx context.Context, subject, by string) (rk.Link, error) {
	aid, err := i.id(subject)
	if err != nil {
		return rk.Link{}, err
	}
	inv, err := i.sign.Reset(ctx, aid, by)
	return rk.Link{URL: inv.Link, Expires: inv.Expires}, wrap(err)
}

// SetRole changes an account's role.
func (i *Issuer) SetRole(ctx context.Context, subject, role string) (rk.Account, error) {
	aid, err := i.id(subject)
	if err != nil {
		return rk.Account{}, err
	}
	a, err := i.sign.SetRole(ctx, aid, signin.Role(role))
	return i.one(ctx, a, err)
}

// Unlock ends the pause of an account's password sign-in.
func (i *Issuer) Unlock(ctx context.Context, subject string) (rk.Account, error) {
	aid, err := i.id(subject)
	if err != nil {
		return rk.Account{}, err
	}
	a, err := i.sign.Unlock(ctx, aid)
	return i.one(ctx, a, err)
}

// Own is the subject of the account a principal names at this issuer.
func (i *Issuer) Own(principal string) (string, error) {
	sub, ok := rk.PersonSubject(principal)
	if _, here := i.sign.AccountOf(principal); !ok || !here {
		return "", fmt.Errorf("%s is no account of this issuer: %w", principal, rk.ErrNotFound)
	}
	return sub, nil
}

// Credentials are the ways an account signs in.
func (i *Issuer) Credentials(ctx context.Context, subject string) ([]rk.Credential, error) {
	aid, err := i.id(subject)
	if err != nil {
		return nil, err
	}
	cs, err := i.sign.Credentials(ctx, aid)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]rk.Credential, 0, len(cs))
	for _, c := range cs {
		out = append(out, rk.Credential{ID: c.ID, Kind: c.Kind, Name: c.Name, CreatedAt: c.CreatedAt, LastUsed: c.LastUsed})
	}
	return out, nil
}

// RemoveCredential removes one of an account's ways to sign in.
func (i *Issuer) RemoveCredential(ctx context.Context, subject, credential string) error {
	aid, err := i.id(subject)
	if err != nil {
		return err
	}
	return wrap(i.sign.RemoveCredential(ctx, aid, credential))
}

// CredentialLink makes the link that adds a credential to an account.
func (i *Issuer) CredentialLink(ctx context.Context, subject, by string) (rk.Link, error) {
	aid, err := i.id(subject)
	if err != nil {
		return rk.Link{}, err
	}
	inv, err := i.sign.CredentialLink(ctx, aid, by)
	return rk.Link{URL: inv.Link, Expires: inv.Expires}, wrap(err)
}

// Administrators says whether an administrator is active.
func (i *Issuer) Administrators(ctx context.Context) (bool, error) {
	after := ""
	for {
		as, next, err := i.sign.Accounts(ctx, signin.AccountQuery{IncludeInactive: true, After: after, Limit: 200})
		if err != nil {
			return false, wrap(err)
		}
		if slices.ContainsFunc(as, func(a signin.Account) bool { return a.Role == RoleAdmin && a.Active && !a.Disabled }) {
			return true, nil
		}
		if next == "" {
			return false, nil
		}
		after = next
	}
}

// Imported is an account of an issuer that served before, such as the
// Zitadel of an earlier release, which this issuer keeps with its subject.
type Imported struct {
	Subject, Name, Login, Email string
	// Role is admin, ops or member.
	Role string
}

// ErrImported says an account has that subject already: it was imported
// before, or had been made here and removed.
var ErrImported = errors.New("an account has that subject already")

// Import keeps an account of another issuer, inactive and with no
// credential, and answers the link that sets its first credential. It
// answers ErrImported for a subject it has had, so that a second run of an
// import skips the accounts the first made, and an error wrapping
// rk.ErrExists for a login that another account has.
func (i *Issuer) Import(ctx context.Context, in Imported, by string) (rk.Link, error) {
	inv, err := i.sign.Import(ctx, signin.ImportedAccount{Subject: in.Subject, Name: in.Name, Login: in.Login, Email: in.Email, Role: signin.Role(in.Role), By: by})
	switch {
	case errors.Is(err, signin.ErrSubjectTaken):
		return rk.Link{}, ErrImported
	case err != nil:
		return rk.Link{}, wrap(err)
	}
	return rk.Link{URL: inv.Link, Expires: inv.Expires}, nil
}

// FirstAdmin makes the invite for the first administrator while no
// administrator is active, ending the one made before that nobody
// redeemed. The link is the caller's to hand to its operator once.
func (i *Issuer) FirstAdmin(ctx context.Context) (rk.Link, error) {
	expires := i.now().Add(signin.InviteLifetime)
	link, err := i.sign.FirstAdministrator(ctx, i.adminEmail)
	if err != nil {
		return rk.Link{}, wrap(err)
	}
	return rk.Link{URL: link, Expires: expires}, nil
}

// KeepFirstAdmin keeps the first administrator's invite in file until it
// is redeemed. The first time, while no administrator is active and there
// is no file, it makes the invite; it never makes another by itself, so a
// link that ended is not replaced behind the operator's back: `rookery
// server first-admin` makes the next, on the local socket. Once an
// administrator is active or the link has ended the file holds no link,
// which tells the install to say nothing of one. It looks again every few
// minutes until then.
func (i *Issuer) KeepFirstAdmin(ctx context.Context, file string) error {
	for {
		done, err := i.keepFirstAdmin(ctx, file)
		if err != nil {
			i.log.Warn("the first administrator's invite: "+err.Error(), "err", err)
		}
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Minute):
		}
	}
}

func (i *Issuer) keepFirstAdmin(ctx context.Context, file string) (done bool, err error) {
	active, err := i.Administrators(ctx)
	if err != nil {
		return false, err
	}
	if active {
		if l, err := config.ReadAdminLink(file); err == nil && l.URL == "" {
			return true, nil
		}
		return true, config.Write(file, config.AdminLink{}, 0o600)
	}
	if l, err := config.ReadAdminLink(file); err == nil {
		if l.URL == "" || l.Expires.After(i.now()) {
			// A link that has not ended stays. An empty one is the file of an
			// administrator who was active once: there is none now, and the
			// operator makes the next invite.
			return l.URL == "", nil
		}
		return true, config.Write(file, config.AdminLink{}, 0o600)
	}
	link, err := i.FirstAdmin(ctx)
	if err != nil {
		return false, err
	}
	return false, config.Write(file, config.AdminLink{URL: link.URL, Expires: link.Expires}, 0o600)
}
