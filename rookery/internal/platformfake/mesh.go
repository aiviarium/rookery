package platformfake

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/platform/api"
)

// meshState is the backend's mesh tables. It has a lock of its own, so
// the mesh does not wait on the rest.
type meshState struct {
	mu      sync.Mutex
	addrs   map[netip.Addr]api.MeshAddress
	certs   map[string]api.MeshCertificate
	invites map[[16]byte]api.MeshInvite
}

func (b *Backend) meshState() *meshState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mesh == nil {
		b.mesh = &meshState{addrs: map[netip.Addr]api.MeshAddress{}, certs: map[string]api.MeshCertificate{}, invites: map[[16]byte]api.MeshInvite{}}
	}
	return b.mesh
}

func (b *Backend) failing() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Fail
}

// Mesh implements api.Platform.
func (p *Platform) Mesh() api.Mesh { return mesh{p.b, p.b.meshState()} }

type mesh struct {
	b *Backend
	s *meshState
}

func (m mesh) Allocate(_ context.Context, owner api.MeshOwner, r api.MeshRange) (api.MeshAddress, error) {
	if err := m.b.failing(); err != nil {
		return api.MeshAddress{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, a := range m.s.addrs {
		if a.Owner == owner {
			return a, nil
		}
	}
	if !r.First.IsValid() || !r.Last.IsValid() || r.Last.Less(r.First) {
		return api.MeshAddress{}, fmt.Errorf("the range %v-%v: %w", r.First, r.Last, api.ErrInvalid)
	}
	for a := r.First; ; a = a.Next() {
		if _, used := m.s.addrs[a]; !used {
			x := api.MeshAddress{Address: a, Owner: owner, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
			m.s.addrs[a] = x
			return x, nil
		}
		if a == r.Last {
			return api.MeshAddress{}, fmt.Errorf("%v-%v: %w", r.First, r.Last, api.ErrFull)
		}
	}
}

func (m mesh) Address(_ context.Context, owner api.MeshOwner) (api.MeshAddress, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, a := range m.s.addrs {
		if a.Owner == owner {
			return a, nil
		}
	}
	return api.MeshAddress{}, fmt.Errorf("the address of %s %s: %w", owner.Kind, owner.ID, api.ErrNotFound)
}

func (m mesh) Release(_ context.Context, owner api.MeshOwner) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for k, a := range m.s.addrs {
		if a.Owner == owner {
			delete(m.s.addrs, k)
			return nil
		}
	}
	return fmt.Errorf("the address of %s %s: %w", owner.Kind, owner.ID, api.ErrNotFound)
}

func (m mesh) Addresses(context.Context) ([]api.MeshAddress, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	out := make([]api.MeshAddress, 0, len(m.s.addrs))
	for _, a := range m.s.addrs {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address.Less(out[j].Address) })
	return out, nil
}

func cloneCert(c api.MeshCertificate) api.MeshCertificate {
	c.Groups = append([]string(nil), c.Groups...)
	if c.RevokedAt != nil {
		at := *c.RevokedAt
		c.RevokedAt = &at
	}
	return c
}

func (m mesh) PutCertificate(_ context.Context, c api.MeshCertificate) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	if c.Fingerprint == "" || c.Owner.Kind == "" {
		return fmt.Errorf("a certificate needs a fingerprint and an owner: %w", api.ErrInvalid)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if _, ok := m.s.certs[c.Fingerprint]; ok {
		return fmt.Errorf("certificate %s: %w", c.Fingerprint, api.ErrExists)
	}
	m.s.certs[c.Fingerprint] = cloneCert(c)
	return nil
}

func (m mesh) Certificate(_ context.Context, fp string) (api.MeshCertificate, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	c, ok := m.s.certs[fp]
	if !ok {
		return c, fmt.Errorf("certificate %s: %w", fp, api.ErrNotFound)
	}
	return cloneCert(c), nil
}

// certCursor is "<unix nanos of NotBefore>/<fingerprint>", as the store's.
func certCursor(c api.MeshCertificate) string {
	return strconv.FormatInt(c.NotBefore.UnixNano(), 10) + "/" + c.Fingerprint
}

// newer orders certificates newest first, then by fingerprint.
func newer(a, b api.MeshCertificate) bool {
	if !a.NotBefore.Equal(b.NotBefore) {
		return a.NotBefore.After(b.NotBefore)
	}
	return a.Fingerprint > b.Fingerprint
}

func (m mesh) Certificates(_ context.Context, q api.MeshCertQuery) (api.MeshCertPage, error) {
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	var after *api.MeshCertificate
	if q.After != "" {
		ns, fp, ok := strings.Cut(q.After, "/")
		n, err := strconv.ParseInt(ns, 10, 64)
		if !ok || err != nil {
			return api.MeshCertPage{}, fmt.Errorf("the cursor %q: %w", q.After, api.ErrInvalid)
		}
		after = &api.MeshCertificate{NotBefore: time.Unix(0, n), Fingerprint: fp}
	}
	m.s.mu.Lock()
	var all []api.MeshCertificate
	for _, c := range m.s.certs {
		switch {
		case q.Owner != nil && c.Owner != *q.Owner,
			q.Principal != "" && c.Principal != q.Principal,
			!q.Since.IsZero() && c.NotBefore.Before(q.Since),
			!q.Expired && !c.NotAfter.After(now),
			after != nil && !newer(*after, c):
			continue
		}
		all = append(all, cloneCert(c))
	}
	m.s.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return newer(all[i], all[j]) })
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	var pg api.MeshCertPage
	if len(all) > limit {
		all = all[:limit]
		pg.Next = certCursor(all[limit-1])
	}
	pg.Certificates = all
	return pg, nil
}

func (m mesh) Claim(_ context.Context, fp, principal string) (api.MeshCertificate, error) {
	if err := m.b.failing(); err != nil {
		return api.MeshCertificate{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	c, ok := m.s.certs[fp]
	if !ok {
		return c, fmt.Errorf("certificate %s: %w", fp, api.ErrNotFound)
	}
	switch c.Principal {
	case "":
		c.Principal = principal
		m.s.certs[fp] = c
	case principal:
	default:
		return api.MeshCertificate{}, fmt.Errorf("certificate %s is another's: %w", fp, api.ErrExists)
	}
	return cloneCert(c), nil
}

func (m mesh) Revoke(_ context.Context, fps []string, at time.Time, by, reason string) ([]api.MeshCertificate, error) {
	if err := m.b.failing(); err != nil {
		return nil, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []api.MeshCertificate
	for _, fp := range fps {
		c, ok := m.s.certs[fp]
		if !ok || c.RevokedAt != nil {
			continue
		}
		t := at.UTC().Truncate(time.Microsecond)
		c.RevokedAt, c.RevokedBy, c.Reason = &t, by, reason
		m.s.certs[fp] = c
		out = append(out, cloneCert(c))
	}
	return out, nil
}

func (m mesh) PruneCertificates(_ context.Context, before time.Time) (int, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	n := 0
	for fp, c := range m.s.certs {
		if c.NotAfter.Before(before) {
			delete(m.s.certs, fp)
			n++
		}
	}
	return n, nil
}

func (m mesh) Blocklist(_ context.Context, now time.Time) ([]api.MeshCertificate, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []api.MeshCertificate
	for _, c := range m.s.certs {
		if c.RevokedAt != nil && c.NotAfter.After(now) {
			out = append(out, cloneCert(c))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fingerprint < out[j].Fingerprint })
	return out, nil
}

func cloneInvite(i api.MeshInvite) api.MeshInvite {
	i.TokenHash = append([]byte(nil), i.TokenHash...)
	if i.Host != nil {
		h := *i.Host
		i.Host = &h
	}
	return i
}

func (m mesh) PutInvite(_ context.Context, inv api.MeshInvite) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	if len(inv.TokenHash) == 0 || (inv.Kind != "person" && inv.Kind != "host") || inv.Uses < 0 {
		return fmt.Errorf("an invite needs a token hash, a kind of person or host, and uses: %w", api.ErrInvalid)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, o := range m.s.invites {
		if o.ID == inv.ID || bytes.Equal(o.TokenHash, inv.TokenHash) {
			return fmt.Errorf("invite: %w", api.ErrExists)
		}
	}
	m.s.invites[inv.ID] = cloneInvite(inv)
	return nil
}

func (m mesh) Invite(_ context.Context, id [16]byte) (api.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	i, ok := m.s.invites[id]
	if !ok {
		return i, fmt.Errorf("invite: %w", api.ErrNotFound)
	}
	return cloneInvite(i), nil
}

func (m mesh) InviteByToken(_ context.Context, h []byte) (api.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, i := range m.s.invites {
		if bytes.Equal(i.TokenHash, h) {
			return cloneInvite(i), nil
		}
	}
	return api.MeshInvite{}, fmt.Errorf("invite: %w", api.ErrNotFound)
}

func (m mesh) UseInvite(_ context.Context, id [16]byte, now time.Time) (api.MeshInvite, error) {
	if err := m.b.failing(); err != nil {
		return api.MeshInvite{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	i, ok := m.s.invites[id]
	if !ok || i.Uses <= 0 || !i.ExpiresAt.After(now) {
		return api.MeshInvite{}, fmt.Errorf("invite: %w", api.ErrNotFound)
	}
	i.Uses--
	m.s.invites[id] = i
	return cloneInvite(i), nil
}

func (m mesh) Invites(_ context.Context, now time.Time) ([]api.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []api.MeshInvite
	for _, i := range m.s.invites {
		if i.Uses > 0 && i.ExpiresAt.After(now) {
			out = append(out, cloneInvite(i))
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.After(out[b].CreatedAt) })
	return out, nil
}

func (m mesh) RemoveInvite(_ context.Context, id [16]byte) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if _, ok := m.s.invites[id]; !ok {
		return fmt.Errorf("invite: %w", api.ErrNotFound)
	}
	delete(m.s.invites, id)
	return nil
}
