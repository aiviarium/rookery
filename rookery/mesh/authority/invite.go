package authority

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// TokenPrefix starts every invite token, with the format's version.
const TokenPrefix = "rkinv1."

// Token is what an invite carries. A machine that is not on the mesh yet
// joins with it: the bootstrap certificate (group invite, which reaches
// only the hub) and its key put it on the mesh, and the secret redeems the
// invite at the hub. The token is a secret as a whole.
type Token struct {
	ID          [16]byte            `json:"id"`
	Secret      []byte              `json:"s"`
	CAs         []byte              `json:"ca"`
	Cert        []byte              `json:"crt"`
	Key         []byte              `json:"key"`
	Lighthouses []nebcfg.Lighthouse `json:"lh"`
	Hub         HubAccess           `json:"hub"`
	Names       map[string]string   `json:"names"`
	MTU         int                 `json:"mtu,omitempty"`
	HubPort     int                 `json:"hubPort"`
}

// Encode is the token as text.
func (t *Token) Encode() string {
	b, _ := json.Marshal(t)
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseToken reads a token.
func ParseToken(s string) (*Token, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, TokenPrefix) {
		return nil, errorf(Invalid, "this is not a Rookery invite (it starts with %s)", TokenPrefix)
	}
	b, err := base64.RawURLEncoding.DecodeString(s[len(TokenPrefix):])
	if err != nil {
		return nil, errorf(Invalid, "the invite is damaged: %v", err)
	}
	var t Token
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, errorf(Invalid, "the invite is damaged: %v", err)
	}
	if len(t.Secret) < 16 || len(t.Cert) == 0 || len(t.Key) == 0 {
		return nil, errorf(Invalid, "the invite is incomplete")
	}
	return &t, nil
}

// Profile is the profile a machine joins with: the bootstrap certificate's
// role, the mesh's lighthouses and names.
func (t *Token) Profile() *nebcfg.Profile {
	return &nebcfg.Profile{Role: "member", CA: "ca.crt", Cert: "host.crt", Key: "host.key", Lighthouses: t.Lighthouses,
		Listen: "0.0.0.0:0", Names: t.Names, MTU: t.MTU, Firewall: nebcfg.Policy("member", t.HubPort)}
}

// Files are the bootstrap certificate's files.
func (t *Token) Files() *nebcfg.Files { return &nebcfg.Files{CA: t.CAs, Cert: t.Cert, Key: t.Key} }

func tokenHash(secret []byte) []byte { h := sha256.Sum256(secret); return h[:] }

// Invite is a new invite, with its token, which is shown once.
type Invite struct {
	api.MeshInvite
	Token string
}

// InviteRequest is an invite to make.
type InviteRequest struct {
	Kind  string // "person" or "host"
	Label string
	Host  *[16]byte
	Life  time.Duration
	Uses  int
	By    string
}

// NewInvite makes an invite with its bootstrap certificate.
func (a *Authority) NewInvite(ctx context.Context, r InviteRequest) (*Invite, error) {
	switch r.Kind {
	case "person":
		if r.Life == 0 {
			r.Life = MaxInviteLife
		}
	case "host":
		if r.Host == nil {
			return nil, errorf(Invalid, "a host invite names its host")
		}
		if r.Life == 0 {
			r.Life = HostInviteLife
		}
		r.Uses = 1
	default:
		return nil, errorf(Invalid, "an invite is for a person or a host, not %q", r.Kind)
	}
	if r.Life < 0 || r.Life > MaxInviteLife {
		return nil, errorf(Invalid, "an invite works for at most %v", MaxInviteLife)
	}
	if r.Uses == 0 {
		r.Uses = 1
	}
	if r.Uses < 0 || r.Uses > 100 {
		return nil, errorf(Invalid, "an invite has 1 to 100 uses")
	}
	hub, err := a.cfg.Hub()
	if err != nil {
		return nil, errorf(Precondition, "the hub's address is not known yet: %v", err)
	}
	id := newID()
	owner := api.MeshOwner{Kind: api.MeshOwnerInvite, ID: hex.EncodeToString(id[:])}
	addr, err := a.p.Mesh().Allocate(ctx, owner, a.inviteRange())
	if errors.Is(err, api.ErrFull) {
		return nil, errorf(Exhausted, "too many invites are open; revoke some or wait for them to expire")
	}
	if err != nil {
		return nil, err
	}
	kp, err := pki.NewKeyPair()
	if err != nil {
		return nil, err
	}
	iss, err := a.sign(ctx, owner, "", "invite-"+hex.EncodeToString(id[:4]), addr.Address, []string{nebcfg.GroupInvite}, kp.Public, r.Life)
	if err != nil {
		_ = a.p.Mesh().Release(ctx, owner)
		return nil, err
	}
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	now := a.cfg.Now()
	inv := api.MeshInvite{ID: id, TokenHash: tokenHash(secret), Kind: r.Kind, Label: r.Label, Host: r.Host, CreatedAt: now,
		CreatedBy: r.By, ExpiresAt: now.Add(r.Life), Uses: r.Uses, Fingerprint: iss.Record.Fingerprint}
	if err := a.p.Mesh().PutInvite(ctx, inv); err != nil {
		return nil, err
	}
	t := &Token{ID: id, Secret: secret, CAs: a.CABundle(), Cert: iss.PEM, Key: kp.PrivatePEM(), Lighthouses: a.cfg.Lighthouses,
		Hub: hub, Names: a.Names(), MTU: a.cfg.MTU, HubPort: a.cfg.HubPort}
	return &Invite{MeshInvite: inv, Token: t.Encode()}, nil
}

// Invites are those that still work.
func (a *Authority) Invites(ctx context.Context) ([]api.MeshInvite, error) {
	return a.p.Mesh().Invites(ctx, a.cfg.Now())
}

// RevokeInvite ends an invite and its bootstrap certificate.
func (a *Authority) RevokeInvite(ctx context.Context, id [16]byte, by string) error {
	inv, err := a.p.Mesh().Invite(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.p.Mesh().RemoveInvite(ctx, id); err != nil && !errors.Is(err, api.ErrNotFound) {
		return err
	}
	return a.retire(ctx, inv, by, "the invite was revoked")
}

// retire blocks an invite's bootstrap certificate and frees its address.
func (a *Authority) retire(ctx context.Context, inv api.MeshInvite, by, reason string) error {
	if inv.Fingerprint != "" {
		rs, err := a.p.Mesh().Revoke(ctx, []string{inv.Fingerprint}, a.cfg.Now(), by, reason)
		if err != nil {
			return err
		}
		if len(rs) > 0 {
			a.changed()
		}
	}
	return a.p.Mesh().Release(ctx, api.MeshOwner{Kind: api.MeshOwnerInvite, ID: hex.EncodeToString(inv.ID[:])})
}

// JoinRequest is a machine redeeming an invite.
type JoinRequest struct {
	Token     string
	PublicKey []byte
	Hostname  string
}

// Joined is what a machine gets.
type Joined struct {
	Issued      *Issued
	Kind        string
	Host        *[16]byte
	Credential  []byte
	Lighthouses []nebcfg.Lighthouse
	Hub         HubAccess
	Names       map[string]string
	TLSCA       []byte
	Identity    *Identity
}

// Join redeems an invite: it signs a certificate for the machine's own
// key, at an address Rookery picks.
func (a *Authority) Join(ctx context.Context, r JoinRequest) (*Joined, error) {
	t, err := ParseToken(r.Token)
	if err != nil {
		return nil, err
	}
	if _, err := pki.ParsePublicKey(r.PublicKey); err != nil {
		return nil, errorf(Invalid, "%v", err)
	}
	inv, err := a.p.Mesh().InviteByToken(ctx, tokenHash(t.Secret))
	if errors.Is(err, api.ErrNotFound) || (err == nil && subtle.ConstantTimeCompare(inv.ID[:], t.ID[:]) != 1) {
		return nil, errorf(Denied, "the invite does not work: it was revoked, used up, or never made here")
	}
	if err != nil {
		return nil, err
	}
	now := a.cfg.Now()
	if !now.Before(inv.ExpiresAt) {
		return nil, errorf(Denied, "the invite expired at %s; ask for a new one", inv.ExpiresAt.Format(time.RFC3339))
	}
	inv, err = a.p.Mesh().UseInvite(ctx, inv.ID, now)
	if errors.Is(err, api.ErrNotFound) {
		return nil, errorf(Exhausted, "the invite is used up; ask for a new one")
	}
	if err != nil {
		return nil, err
	}
	hub, err := a.cfg.Hub()
	if err != nil {
		return nil, errorf(Precondition, "the hub's address is not known: %v", err)
	}
	out := &Joined{Kind: inv.Kind, Lighthouses: a.cfg.Lighthouses, Hub: hub, Names: a.Names(), TLSCA: a.cfg.TLSCA, Identity: a.cfg.Identity}
	switch inv.Kind {
	case "host":
		id := *inv.Host
		h, err := a.p.Hosts().Get(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("mesh: the invite's host: %w", err)
		}
		owner := api.MeshOwner{Kind: api.MeshOwnerHost, ID: hex.EncodeToString(id[:])}
		addr, err := a.allocate(ctx, owner)
		if err != nil {
			return nil, err
		}
		if out.Issued, err = a.sign(ctx, owner, "node:"+HostNode(id), certName(h.Name, "host"), addr, hostGroups(h), r.PublicKey, HostLife); err != nil {
			return nil, err
		}
		out.Host = &id
		if a.cfg.HostLink != nil {
			if out.Credential, err = a.cfg.HostLink(ctx, id); err != nil {
				return nil, fmt.Errorf("mesh: the host's hub link: %w", err)
			}
		}
		out.Identity = nil
	default:
		mid := newID()
		owner := api.MeshOwner{Kind: api.MeshOwnerMachine, ID: hex.EncodeToString(mid[:])}
		addr, err := a.allocate(ctx, owner)
		if err != nil {
			return nil, err
		}
		name := certName(r.Hostname, "machine-"+hex.EncodeToString(mid[:3]))
		if out.Issued, err = a.sign(ctx, owner, "", name, addr, []string{nebcfg.GroupUser}, r.PublicKey, UserLife); err != nil {
			return nil, err
		}
	}
	if inv.Uses == 0 {
		// The joining machine still talks over the bootstrap certificate
		// until it has the answer; block it a little later.
		time.AfterFunc(a.cfg.RetireAfter, func() {
			rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := a.retire(rctx, inv, "rookery", "the invite was used up"); err != nil {
				a.log.Warn("cannot retire an invite's bootstrap certificate; the next sweep does", "invite", hex.EncodeToString(inv.ID[:]), "err", err)
			}
		})
	}
	a.log.Info("a machine joined the mesh", "kind", inv.Kind, "address", out.Issued.Address, "invite", hex.EncodeToString(inv.ID[:]))
	return out, nil
}

func (a *Authority) allocate(ctx context.Context, owner api.MeshOwner) (netip.Addr, error) {
	ad, err := a.p.Mesh().Allocate(ctx, owner, a.memberRange())
	if errors.Is(err, api.ErrFull) {
		return netip.Addr{}, errorf(Exhausted, "the overlay %v has no free address", a.cfg.Network)
	}
	return ad.Address, err
}

func hostGroups(h api.Host) []string {
	if h.Type == api.HostNest {
		return []string{nebcfg.GroupHost, nebcfg.GroupNest}
	}
	return []string{nebcfg.GroupHost}
}

// Sweep retires the bootstrap certificates of invites that no longer
// work, which a restart may have left.
func (a *Authority) Sweep(ctx context.Context) error {
	now := a.cfg.Now()
	after := ""
	for {
		page, err := a.p.Mesh().Certificates(ctx, api.MeshCertQuery{Now: now, Limit: 500, After: after})
		if err != nil {
			return err
		}
		for _, c := range page.Certificates {
			if c.Owner.Kind != api.MeshOwnerInvite || c.RevokedAt != nil {
				continue
			}
			var id [16]byte
			if b, err := hex.DecodeString(c.Owner.ID); err == nil && len(b) == 16 {
				copy(id[:], b)
			}
			inv, err := a.p.Mesh().Invite(ctx, id)
			if err == nil && inv.Uses > 0 && now.Before(inv.ExpiresAt) {
				continue
			}
			if errors.Is(err, api.ErrNotFound) {
				inv = api.MeshInvite{ID: id, Fingerprint: c.Fingerprint}
			} else if err != nil {
				return err
			}
			if err := a.retire(ctx, inv, "rookery", "the invite no longer works"); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		after = page.Next
	}
}
