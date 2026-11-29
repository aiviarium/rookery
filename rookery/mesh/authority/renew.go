package authority

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// RenewRequest is a renewal: the caller as the hub named it, its new
// public key, and for a person's machine the certificate it renews.
type RenewRequest struct {
	Principal string
	PublicKey []byte
	Current   string
}

// Renew signs a new certificate for the caller's own key. The address and
// groups are Rookery's records; a host renews as node:host.<id>, a
// person's machine as user:<sub> naming its current certificate, which
// the first renewal after joining claims for that person.
func (a *Authority) Renew(ctx context.Context, r RenewRequest) (*Issued, error) {
	if _, err := pki.ParsePublicKey(r.PublicKey); err != nil {
		return nil, errorf(Invalid, "%v", err)
	}
	now := a.cfg.Now()
	switch {
	case strings.HasPrefix(r.Principal, "node:host."):
		hx := strings.TrimPrefix(r.Principal, "node:host.")
		b, err := hex.DecodeString(hx)
		if err != nil || len(b) != 16 {
			return nil, errorf(Denied, "%s is not a host's node", r.Principal)
		}
		var id [16]byte
		copy(id[:], b)
		h, err := a.p.Hosts().Get(ctx, id)
		if errors.Is(err, api.ErrNotFound) {
			return nil, errorf(Denied, "no host %s", hx)
		}
		if err != nil {
			return nil, err
		}
		owner := api.MeshOwner{Kind: api.MeshOwnerHost, ID: hx}
		ad, err := a.p.Mesh().Address(ctx, owner)
		if errors.Is(err, api.ErrNotFound) {
			return nil, errorf(Denied, "host %s has no overlay address; it joins with an invite first", h.Name)
		}
		if err != nil {
			return nil, err
		}
		if err := a.limit(ctx, owner, now); err != nil {
			return nil, err
		}
		return a.sign(ctx, owner, r.Principal, certName(h.Name, "host"), ad.Address, hostGroups(h), r.PublicKey, HostLife)
	case strings.HasPrefix(r.Principal, "user:"):
		if r.Current == "" {
			return nil, errorf(Invalid, "a person's machine names the certificate it renews (current)")
		}
		cur, err := a.p.Mesh().Certificate(ctx, r.Current)
		if errors.Is(err, api.ErrNotFound) {
			return nil, errorf(Denied, "Rookery did not sign the certificate %s", r.Current)
		}
		if err != nil {
			return nil, err
		}
		if cur.Owner.Kind != api.MeshOwnerMachine {
			return nil, errorf(Denied, "the certificate %s is not a person's machine's", r.Current)
		}
		if cur.RevokedAt != nil {
			return nil, errorf(Denied, "the certificate %s was revoked; join again with a new invite", r.Current)
		}
		if !now.Before(cur.NotAfter) {
			return nil, errorf(Denied, "the certificate %s expired; join again with a new invite", r.Current)
		}
		switch cur.Principal {
		case "":
			if cur, err = a.p.Mesh().Claim(ctx, cur.Fingerprint, r.Principal); errors.Is(err, api.ErrExists) {
				return nil, errorf(Denied, "the certificate %s is someone else's", r.Current)
			} else if err != nil {
				return nil, err
			}
		case r.Principal:
		default:
			return nil, errorf(Denied, "the certificate %s is someone else's", r.Current)
		}
		if err := a.limit(ctx, cur.Owner, now); err != nil {
			return nil, err
		}
		return a.sign(ctx, cur.Owner, r.Principal, cur.Name, cur.Address, []string{nebcfg.GroupUser}, r.PublicKey, UserLife)
	}
	return nil, errorf(Denied, "only hosts and people renew certificates, not %s", r.Principal)
}

// limit refuses a renewal when the owner got RenewLimit certificates in
// the last RenewWindow: a stolen identity cannot mint certificates fast.
func (a *Authority) limit(ctx context.Context, owner api.MeshOwner, now time.Time) error {
	page, err := a.p.Mesh().Certificates(ctx, api.MeshCertQuery{Owner: &owner, Since: now.Add(-RenewWindow - pki.Backdate), Expired: true, Now: now, Limit: RenewLimit + 1})
	if err != nil {
		return err
	}
	if len(page.Certificates) >= RenewLimit {
		return errorf(Exhausted, "%d certificates in the last %v already; try again later", len(page.Certificates), RenewWindow)
	}
	return nil
}

// Target is what to revoke: one certificate, a host's or a person's.
type Target struct {
	Fingerprint string
	Host        *[16]byte
	Principal   string
}

// Revoke puts certificates on the blocklist and tells the distributor.
func (a *Authority) Revoke(ctx context.Context, t Target, by, reason string) ([]api.MeshCertificate, error) {
	var fps []string
	switch {
	case t.Fingerprint != "":
		if _, err := a.p.Mesh().Certificate(ctx, t.Fingerprint); errors.Is(err, api.ErrNotFound) {
			return nil, errorf(NotFound, "no certificate %s", t.Fingerprint)
		} else if err != nil {
			return nil, err
		}
		fps = []string{t.Fingerprint}
	case t.Host != nil:
		owner := api.MeshOwner{Kind: api.MeshOwnerHost, ID: hex.EncodeToString(t.Host[:])}
		cs, err := a.all(ctx, api.MeshCertQuery{Owner: &owner})
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			fps = append(fps, c.Fingerprint)
		}
	case t.Principal != "":
		cs, err := a.all(ctx, api.MeshCertQuery{Principal: t.Principal})
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			fps = append(fps, c.Fingerprint)
		}
	default:
		return nil, errorf(Invalid, "say what to revoke")
	}
	if len(fps) == 0 {
		return nil, errorf(NotFound, "no valid certificate to revoke")
	}
	rs, err := a.p.Mesh().Revoke(ctx, fps, a.cfg.Now(), by, reason)
	if err != nil {
		return nil, err
	}
	if len(rs) > 0 {
		a.log.Info("revoked certificates", "count", len(rs), "by", by)
		a.changed()
	}
	return rs, nil
}

func (a *Authority) all(ctx context.Context, q api.MeshCertQuery) ([]api.MeshCertificate, error) {
	q.Now, q.Limit = a.cfg.Now(), 500
	var out []api.MeshCertificate
	for {
		page, err := a.p.Mesh().Certificates(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Certificates...)
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}

// Certificates is a page of the certificates Rookery signed.
func (a *Authority) Certificates(ctx context.Context, q api.MeshCertQuery) (api.MeshCertPage, error) {
	q.Now = a.cfg.Now()
	return a.p.Mesh().Certificates(ctx, q)
}

// HostConfig is a host's mesh configuration as Rookery computes it.
type HostConfig struct {
	Revision    uint64
	CAs         [][]byte
	Blocklist   []string
	Lighthouses []nebcfg.Lighthouse
	Firewall    []nebcfg.Rule
	MTU         int
	Names       map[string]string
}

// HostConfig computes what every host runs with now.
func (a *Authority) HostConfig(ctx context.Context) (*HostConfig, error) {
	bl, err := a.Blocklist(ctx)
	if err != nil {
		return nil, err
	}
	var cas [][]byte
	for _, c := range a.CAs() {
		cas = append(cas, pki.MustPEM(c))
	}
	return &HostConfig{Revision: uint64(a.cfg.Now().UnixMilli()), CAs: cas, Blocklist: bl, Lighthouses: slices.Clone(a.cfg.Lighthouses),
		Firewall: nebcfg.Policy("host", a.cfg.HubPort).Inbound, MTU: a.cfg.MTU, Names: a.Names()}, nil
}
