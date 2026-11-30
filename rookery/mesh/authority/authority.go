// Package authority is Rookery as the mesh's certificate authority (plan
// section 6, interface rookery.mesh@1): it holds the online CA, hands out
// overlay addresses from the store, signs certificates for invites and
// renewals, and keeps the blocklist. It knows nothing of Sparrow; the facet
// in package meshfacet calls it, and the distributor in package push sends
// what it decides to the machines.
//
// Addresses and groups always come from Rookery's records, never from a
// request: a renewal names only a new public key (and, for a person's
// machine, which certificate it renews).
package authority

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/slackhq/nebula/cert"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// Lifetimes. Certificates are short-lived and renewed at
// half-life, so a lost machine drops off within days even if no one
// revokes it.
const (
	HostLife        = 7 * 24 * time.Hour
	UserLife        = 30 * 24 * time.Hour
	MaxInviteLife   = 24 * time.Hour
	HostInviteLife  = time.Hour
	RenewLimit      = 4
	RenewWindow     = time.Hour
	BootstrapRetire = 30 * time.Second
)

// Where the CAs live in the platform, namespace rookery: the certificates
// in storage, the online CA's key as a secret.
const (
	Namespace    = api.RookeryNamespace
	StorageCAs   = "mesh.cas"
	SecretCAKey  = "mesh.online-ca-key"
	ControlOwner = "control"
)

var caKey = api.SecretKey{Namespace: Namespace, Name: SecretCAKey}

func cas(p api.Platform) stored.Records {
	return stored.Records{Storage: p.Storage(), Namespace: Namespace}
}

// Kind is what went wrong, for the facet's status codes.
type Kind int

// Kinds of error.
const (
	Invalid Kind = iota + 1
	Denied
	Exhausted
	NotFound
	Precondition
)

// Error is a refusal the caller can act on.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func errorf(k Kind, f string, a ...any) error { return &Error{Kind: k, Msg: fmt.Sprintf(f, a...)} }

// KindOf is an error's kind, or 0.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return 0
}

// HubAccess is how a machine reaches the hub over the mesh.
type HubAccess struct {
	URL          string `json:"url"`
	WebSocketURL string `json:"ws,omitempty"`
	Pin          []byte `json:"pin"`
}

// Identity is where people sign in.
type Identity struct {
	Issuer   string
	ClientID string
}

// Config is what the authority is told by `rookery serve`.
type Config struct {
	// Network is the overlay, such as 10.42.0.0/16.
	Network     netip.Prefix
	Lighthouses []nebcfg.Lighthouse
	HubPort     int
	MTU         int
	// Hub says how to reach the hub; it is read at each join, since the
	// hub writes its pin when it starts.
	Hub      func() (HubAccess, error)
	TLSCA    []byte
	Identity *Identity
	// HostLink returns a host's hub credential, making one if needed.
	HostLink func(ctx context.Context, host [16]byte) ([]byte, error)
	// Import are CA files to load when the platform holds no CA yet (the
	// first start after an install).
	Import ImportFiles
	// RetireAfter is how long a used-up invite's bootstrap certificate
	// keeps working, so the joining machine gets its answer over it.
	RetireAfter time.Duration
	Now         func() time.Time
	Log         *slog.Logger
}

// ImportFiles are the CA files an install leaves. The online CA's key
// file is removed once the platform holds the key.
type ImportFiles struct {
	OnlineCert, OnlineKey, OfflineCert string
}

// Authority is the mesh's CA.
type Authority struct {
	p   api.Platform
	cfg Config
	log *slog.Logger

	online  *pki.CA
	offline cert.Certificate

	mu   sync.Mutex
	subs []chan struct{}
}

type storedCAs struct {
	Online  string `json:"online"`
	Offline string `json:"offline"`
}

// Load reads the CAs from the platform, importing them from files the
// first time.
func Load(ctx context.Context, p api.Platform, cfg Config) (*Authority, error) {
	if !cfg.Network.IsValid() || cfg.Network.Bits() > 22 || !cfg.Network.Addr().Is4() {
		return nil, fmt.Errorf("mesh: the overlay %v must be IPv4 and at least a /22", cfg.Network)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.RetireAfter == 0 {
		cfg.RetireAfter = BootstrapRetire
	}
	if cfg.MTU == 0 {
		cfg.MTU = nebcfg.DefaultMTU
	}
	a := &Authority{p: p, cfg: cfg, log: cfg.Log}
	var s storedCAs
	e, err := cas(p).Get(ctx, StorageCAs, &s)
	switch {
	case err != nil:
		return nil, fmt.Errorf("mesh: the CAs: %w", err)
	case e == nil:
		if err := a.importCAs(ctx); err != nil {
			return nil, err
		}
	default:
		key, err := p.Secrets().Get(ctx, caKey)
		if err != nil {
			return nil, fmt.Errorf("mesh: the online CA's key: %w", err)
		}
		if a.online, err = pki.ParseCA([]byte(s.Online), key); err != nil {
			return nil, err
		}
		off, err := pki.ParseCA([]byte(s.Offline), nil)
		if err != nil {
			return nil, err
		}
		a.offline = off.Cert
	}
	if a.online.Key == nil {
		return nil, errors.New("mesh: the online CA has no key")
	}
	a.dropImportedKey()
	// The control host's address is the infrastructure range's first,
	// which its offline certificate names.
	ctl := a.infraRange().First
	if _, err := p.Mesh().Allocate(ctx, api.MeshOwner{Kind: api.MeshOwnerInfra, ID: ControlOwner}, api.MeshRange{First: ctl, Last: ctl}); err != nil && !errors.Is(err, api.ErrFull) {
		return nil, fmt.Errorf("mesh: record the control host's address: %w", err)
	}
	return a, nil
}

func (a *Authority) importCAs(ctx context.Context) error {
	f := a.cfg.Import
	if f.OnlineCert == "" || f.OfflineCert == "" {
		return errors.New("mesh: the platform holds no CA and none is given to import; run `rookery server install`")
	}
	on, err := pki.LoadCA(f.OnlineCert, f.OnlineKey)
	if err != nil {
		return fmt.Errorf("mesh: the online CA: %w", err)
	}
	off, err := pki.LoadCA(f.OfflineCert, "")
	if err != nil {
		return fmt.Errorf("mesh: the offline CA: %w", err)
	}
	if !slices.Equal(sortedCopy(on.Cert.Groups()), sortedCopy(nebcfg.OnlineGroups)) {
		return fmt.Errorf("mesh: the online CA %s signs %v, not %v", on.Cert.Name(), on.Cert.Groups(), nebcfg.OnlineGroups)
	}
	if err := a.p.Secrets().Set(ctx, caKey, on.KeyPEM(), api.System.Principal); err != nil {
		return err
	}
	if err := cas(a.p).Put(ctx, StorageCAs, storedCAs{Online: string(on.CertPEM()), Offline: string(pki.MustPEM(off.Cert))}, nil); err != nil {
		return err
	}
	a.online, a.offline = on, off.Cert
	a.log.Info("imported the mesh's CAs", "online", on.Fingerprint(), "offline", pki.Fingerprint(off.Cert))
	return nil
}

// dropImportedKey removes the online CA's key file once the platform holds
// the key, so it is not kept on disk beside the sealed copy.
func (a *Authority) dropImportedKey() {
	f := a.cfg.Import.OnlineKey
	if f == "" {
		return
	}
	if err := os.Remove(f); err == nil {
		a.log.Info("removed the online CA's key file, which the database holds now", "file", f)
	} else if !errors.Is(err, os.ErrNotExist) {
		a.log.Warn("cannot remove the online CA's key file, which the database holds", "file", f, "err", err)
	}
}

func sortedCopy(s []string) []string { c := slices.Clone(s); slices.Sort(c); return c }

// CAs are the CA certificates every machine trusts.
func (a *Authority) CAs() []cert.Certificate { return []cert.Certificate{a.online.Cert, a.offline} }

// CABundle is CAs as PEM.
func (a *Authority) CABundle() []byte { return pki.Bundle(a.CAs()...) }

// Online is the online CA's certificate.
func (a *Authority) Online() cert.Certificate { return a.online.Cert }

// Offline is the offline CA's certificate.
func (a *Authority) Offline() cert.Certificate { return a.offline }

// Config is the authority's configuration.
func (a *Authority) Config() Config { return a.cfg }

// Names are the mesh's stable names, all on the control host.
func (a *Authority) Names() map[string]string {
	c := a.infraRange().First.String()
	return map[string]string{nebcfg.HubName: c, nebcfg.IdentityName: c}
}

// The overlay's parts: infrastructure in its first /24, invites'
// bootstrap certificates in its last, and hosts and people between.
func (a *Authority) infraRange() api.MeshRange {
	first := a.cfg.Network.Masked().Addr()
	return api.MeshRange{First: first.Next(), Last: offset(first, 254)}
}

func (a *Authority) inviteRange() api.MeshRange {
	last := lastAddr(a.cfg.Network)
	return api.MeshRange{First: offset(last, -254), Last: offset(last, -1)}
}

func (a *Authority) memberRange() api.MeshRange {
	first := a.cfg.Network.Masked().Addr()
	last := lastAddr(a.cfg.Network)
	return api.MeshRange{First: offset(first, 257), Last: offset(last, -257)}
}

func offset(a netip.Addr, n int) netip.Addr {
	b := a.As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v = uint32(int64(v) + int64(n))
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

func lastAddr(p netip.Prefix) netip.Addr {
	return offset(p.Masked().Addr(), (1<<(32-p.Bits()))-1)
}

// PruneAfter is how long an expired certificate's record is kept, for the record, before it is forgotten.
const PruneAfter = 7 * 24 * time.Hour

// Issued is a certificate the authority signed.
type Issued struct {
	Cert    cert.Certificate
	Record  api.MeshCertificate
	CAs     []cert.Certificate
	PEM     []byte
	Address netip.Addr
}

func (a *Authority) sign(ctx context.Context, owner api.MeshOwner, principal, name string, addr netip.Addr, groups []string, pub []byte, life time.Duration) (*Issued, error) {
	c, err := a.online.Sign(pki.Request{Name: name, Network: netip.PrefixFrom(addr, a.cfg.Network.Bits()), Groups: groups, PublicKey: pub, Life: life})
	if err != nil {
		return nil, errorf(Invalid, "%v", err)
	}
	rec := api.MeshCertificate{Fingerprint: pki.Fingerprint(c), Owner: owner, Principal: principal, Name: name, Address: addr,
		Groups: slices.Clone(groups), CA: a.online.Fingerprint(), NotBefore: c.NotBefore(), NotAfter: c.NotAfter()}
	if err := a.p.Mesh().PutCertificate(ctx, rec); err != nil {
		return nil, fmt.Errorf("mesh: record the certificate: %w", err)
	}
	// Each issue also forgets the certificates that expired a while ago, so the records don't pile up as
	// machines renew and are made again. Best effort: the next issue tries again.
	_, _ = a.p.Mesh().PruneCertificates(ctx, a.cfg.Now().Add(-PruneAfter))
	return &Issued{Cert: c, Record: rec, CAs: a.CAs(), PEM: pki.MustPEM(c), Address: addr}, nil
}

func newID() [16]byte {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

// HostNode is a host's node at the hub.
func HostNode(id [16]byte) string { return "host." + hex.EncodeToString(id[:]) }

// certName makes a name Nebula's DNS can serve: lower case, letters,
// digits and dashes.
func certName(s, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		case r == ' ' || r == '_':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return fallback
	}
	if len(out) > 63 {
		out = out[:63]
	}
	return out
}

// Subscribe returns a channel that receives a value, coalesced, after the
// blocklist changes, until ctx ends.
func (a *Authority) Subscribe(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	a.mu.Lock()
	a.subs = append(a.subs, ch)
	a.mu.Unlock()
	go func() {
		<-ctx.Done()
		a.mu.Lock()
		defer a.mu.Unlock()
		for i, c := range a.subs {
			if c == ch {
				a.subs = append(a.subs[:i], a.subs[i+1:]...)
				break
			}
		}
	}()
	return ch
}

func (a *Authority) changed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Blocklist is the fingerprints every machine refuses.
func (a *Authority) Blocklist(ctx context.Context) ([]string, error) {
	rs, err := a.p.Mesh().Blocklist(ctx, a.cfg.Now())
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Fingerprint)
	}
	slices.Sort(out)
	return out, nil
}

// Revocations are the blocklist's records.
func (a *Authority) Revocations(ctx context.Context) ([]api.MeshCertificate, error) {
	return a.p.Mesh().Blocklist(ctx, a.cfg.Now())
}

// Status counts the certificates.
type Status struct {
	Issued, Revoked int
}

// Status reports how many certificates are valid and revoked.
func (a *Authority) Status(ctx context.Context) (Status, error) {
	var st Status
	after := ""
	for {
		page, err := a.p.Mesh().Certificates(ctx, api.MeshCertQuery{Now: a.cfg.Now(), Limit: 500, After: after})
		if err != nil {
			return st, err
		}
		for _, c := range page.Certificates {
			if c.RevokedAt == nil {
				st.Issued++
			}
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	bl, err := a.p.Mesh().Blocklist(ctx, a.cfg.Now())
	st.Revoked = len(bl)
	return st, err
}
