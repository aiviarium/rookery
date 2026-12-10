// Package accountsfacet is the facet rookery.accounts (interface
// rookery.accounts@1): the accounts at the issuer rookery serve serves, for
// administrators, and each signed-in person's own credentials. A server
// that trusts another issuer answers every method with unavailable.
package accountsfacet

import (
	"context"
	"errors"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.accounts"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// maxPage is the most accounts a page holds.
const maxPage = 500

type accountsFacet struct {
	facet.Base
	// idp is nil where no issuer runs, as on a single machine.
	idp rk.IdentityProvider
}

// Build makes the facet. Without an identity provider of Rookery's own it
// still answers, with unavailable; a single machine publishes none.
func Build(d facet.Deps) (*node.Facet, error) {
	if d.Single {
		return nil, nil
	}
	f := &accountsFacet{Base: facet.NewBase(d, interfaces.Accounts, Name), idp: d.Identity}
	return f.Bind(map[string]facet.Handler{
		"Accounts.list":             f.manage(f.list),
		"Accounts.invite":           f.manage(f.invite),
		"Accounts.deactivate":       f.manage(f.setActive(false)),
		"Accounts.reactivate":       f.manage(f.setActive(true)),
		"Accounts.remove":           f.manage(f.remove),
		"Accounts.reset":            f.manage(f.reset),
		"Accounts.setRole":          f.manage(f.setRole),
		"Accounts.unlock":           f.manage(f.unlock),
		"Accounts.credentials":      f.own(f.credentials),
		"Accounts.removeCredential": f.own(f.removeCredential),
		"Accounts.credentialLink":   f.own(f.credentialLink),
		"Accounts.firstAdmin":       f.manage(f.firstAdmin),
	})
}

// manage is a method for administrators.
func (f *accountsFacet) manage(h facet.Handler) facet.Handler {
	return func(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
		if f.idp == nil {
			return nil, f.unavailable()
		}
		if err := facet.NeedAdmin(c); err != nil {
			return nil, err
		}
		return h(ctx, call, c)
	}
}

// own is a method on the caller's own account, which the issuer finds by
// the principal.
func (f *accountsFacet) own(h func(ctx context.Context, call *session.ServerCall, c facet.Caller, subject string) (any, error)) facet.Handler {
	return func(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
		if f.idp == nil {
			return nil, f.unavailable()
		}
		sub, err := f.idp.Own(c.Principal)
		if err != nil {
			if errors.Is(err, rk.ErrNotFound) {
				return nil, session.Errorf(status.NotFound, "you have no account at this issuer")
			}
			return nil, err
		}
		return h(ctx, call, c, sub)
	}
}

func (f *accountsFacet) unavailable() error {
	return session.Errorf(status.Unavailable, "this server trusts another issuer, which manages its accounts")
}

func (f *accountsFacet) accountOut(a rk.Account) value.Struct {
	return f.Struct("Account", map[string]any{"subject": a.Subject, "name": a.Name, "login": a.Login, "email": facet.Opt(a.Email),
		"state": f.T.Enum("AccountState." + string(a.State)), "machine": false, "role": facet.Opt(a.Role)})
}

// subject reads the account a call names, which is not the caller's own
// when what changes would lock them out.
func (f *accountsFacet) subject(c facet.Caller, call *session.ServerCall, self string) (string, error) {
	in, err := call.Input()
	if err != nil {
		return "", err
	}
	sub, _ := in.(string)
	if sub == "" {
		return "", facet.Invalid("name the account by its subject")
	}
	if own, _ := rk.PersonSubject(c.Principal); self != "" && own == sub {
		return "", session.Errorf(status.FailedPrecondition, "you cannot %s your own account; ask another administrator", self)
	}
	return sub, nil
}

func (f *accountsFacet) list(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "AccountQuery")
	if err != nil {
		return nil, err
	}
	as, next, err := f.idp.Accounts(ctx, int(min(sval.Uint(in, "limit"), maxPage)), cursor(in["after"]))
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(as))
	for _, a := range as {
		out = append(out, f.accountOut(a))
	}
	return f.Struct("AccountPage", map[string]any{"accounts": out, "next": cursorOut(next)}), nil
}

func cursorOut(s string) any {
	if s == "" {
		return nil
	}
	return []byte(s)
}

// The cursor is the provider's, opaque to callers.
func cursor(v any) string {
	b, _ := v.([]byte)
	return string(b)
}

func (f *accountsFacet) invite(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "Invite")
	if err != nil {
		return nil, err
	}
	if in["mail"] == true {
		return nil, facet.Invalid("the issuer sends no mail: pass the invite's link on yourself")
	}
	inv := rk.Invite{Email: strings.TrimSpace(sval.String(in, "email")), Name: strings.TrimSpace(sval.String(in, "name")),
		Role: sval.String(in, "role"), By: c.By()}
	if !strings.Contains(inv.Email, "@") || inv.Name == "" {
		return nil, facet.Invalid("an invite needs an email address and a name")
	}
	res, err := f.idp.Invite(ctx, inv)
	f.Audit(ctx, c, "account.invite", "account://"+res.Account.Subject, rk.Values{"email": inv.Email, "role": res.Account.Role}, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("Invited", map[string]any{"account": f.accountOut(res.Account), "link": res.Link.URL}), nil
}

func (f *accountsFacet) setActive(active bool) facet.Handler {
	verb := map[bool]string{true: "reactivate", false: "deactivate"}[active]
	self := verb
	if active {
		self = ""
	}
	return func(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
		sub, err := f.subject(c, call, self)
		if err != nil {
			return nil, err
		}
		a, err := f.idp.SetActive(ctx, sub, active)
		f.Audit(ctx, c, "account."+verb, "account://"+sub, nil, err)
		if err != nil {
			return nil, err
		}
		return f.accountOut(a), nil
	}
}

func (f *accountsFacet) remove(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	sub, err := f.subject(c, call, "remove")
	if err != nil {
		return nil, err
	}
	err = f.idp.Remove(ctx, sub)
	f.Audit(ctx, c, "account.remove", "account://"+sub, nil, err)
	return nil, err
}

func (f *accountsFacet) reset(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "PasswordReset")
	if err != nil {
		return nil, err
	}
	sub := sval.String(in, "subject")
	if sub == "" {
		return nil, facet.Invalid("name the account by its subject")
	}
	if in["mail"] == true {
		return nil, facet.Invalid("the issuer sends no mail: pass the link on yourself")
	}
	link, err := f.idp.Reset(ctx, sub, c.By())
	f.Audit(ctx, c, "account.reset", "account://"+sub, nil, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("ResetStarted", map[string]any{"link": link.URL}), nil
}

func (f *accountsFacet) setRole(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "RoleChange")
	if err != nil {
		return nil, err
	}
	sub, role := sval.String(in, "subject"), sval.String(in, "role")
	if sub == "" || role == "" {
		return nil, facet.Invalid("name the account by its subject and give its role")
	}
	if own, _ := rk.PersonSubject(c.Principal); own == sub {
		return nil, session.Errorf(status.FailedPrecondition, "you cannot change your own role; ask another administrator")
	}
	a, err := f.idp.SetRole(ctx, sub, role)
	f.Audit(ctx, c, "account.set_role", "account://"+sub, rk.Values{"role": role}, err)
	if err != nil {
		return nil, err
	}
	return f.accountOut(a), nil
}

func (f *accountsFacet) unlock(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	sub, err := f.subject(c, call, "")
	if err != nil {
		return nil, err
	}
	a, err := f.idp.Unlock(ctx, sub)
	f.Audit(ctx, c, "account.unlock", "account://"+sub, nil, err)
	if err != nil {
		return nil, err
	}
	return f.accountOut(a), nil
}

func (f *accountsFacet) credentials(ctx context.Context, _ *session.ServerCall, c facet.Caller, sub string) (any, error) {
	cs, err := f.idp.Credentials(ctx, sub)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(cs))
	for _, cr := range cs {
		out = append(out, f.Struct("Credential", map[string]any{"id": cr.ID, "kind": cr.Kind, "name": cr.Name,
			"createdAt": cr.CreatedAt, "lastUsedAt": facet.OptTime(cr.LastUsed)}))
	}
	return out, nil
}

func (f *accountsFacet) removeCredential(ctx context.Context, call *session.ServerCall, c facet.Caller, sub string) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, _ := in.(string)
	if id == "" {
		return nil, facet.Invalid("name the credential by its id")
	}
	err = f.idp.RemoveCredential(ctx, sub, id)
	f.Audit(ctx, c, "account.remove_credential", "account://"+sub, rk.Values{"credential": id}, err)
	return nil, err
}

// firstAdmin is the break-glass for an operator who lost the first
// administrator's invite: it is asked on the server's local socket, and the
// issuer refuses it while an administrator is active.
func (f *accountsFacet) firstAdmin(ctx context.Context, _ *session.ServerCall, c facet.Caller) (any, error) {
	if !c.Local {
		return nil, session.Errorf(status.PermissionDenied, "this is asked on the server's local socket: run `rookery server first-admin` there")
	}
	link, err := f.idp.FirstAdmin(ctx)
	f.Audit(ctx, c, "account.first_admin", "issuer://", nil, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("FirstAdminLink", map[string]any{"link": link.URL, "expiresAt": link.Expires}), nil
}

func (f *accountsFacet) credentialLink(ctx context.Context, _ *session.ServerCall, c facet.Caller, sub string) (any, error) {
	link, err := f.idp.CredentialLink(ctx, sub, c.By())
	f.Audit(ctx, c, "account.credential_link", "account://"+sub, nil, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("CredentialLink", map[string]any{"link": link.URL, "expiresAt": link.Expires}), nil
}
