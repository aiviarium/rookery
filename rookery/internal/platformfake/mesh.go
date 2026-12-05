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

	"github.com/aiviarium/rookery/rookery/rk"
)

// meshState is the backend's mesh tables. It has a lock of its own, so
// the mesh does not wait on the rest.
type meshState struct {
	mu      sync.Mutex
	addrs   map[netip.Addr]rk.MeshAddress
	certs   map[string]rk.MeshCertificate
	invites map[[16]byte]rk.MeshInvite
}

func (b *Backend) meshState() *meshState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mesh == nil {
		b.mesh = &meshState{addrs: map[netip.Addr]rk.MeshAddress{}, certs: map[string]rk.MeshCertificate{}, invites: map[[16]byte]rk.MeshInvite{}}
	}
	return b.mesh
}

func (b *Backend) failing() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Fail
}

// Mesh implements rk.State.
func (p *Platform) Mesh() rk.Mesh { return mesh{p.b, p.b.meshState()} }

type mesh struct {
	b *Backend
	s *meshState
}

func (m mesh) Allocate(_ context.Context, owner rk.MeshOwner, r rk.MeshRange) (rk.MeshAddress, error) {
	if err := m.b.failing(); err != nil {
		return rk.MeshAddress{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, a := range m.s.addrs {
		if a.Owner == owner {
			return a, nil
		}
	}
	if !r.First.IsValid() || !r.Last.IsValid() || r.Last.Less(r.First) {
		return rk.MeshAddress{}, fmt.Errorf("the range %v-%v: %w", r.First, r.Last, rk.ErrInvalid)
	}
	for a := r.First; ; a = a.Next() {
		if _, used := m.s.addrs[a]; !used {
			x := rk.MeshAddress{Address: a, Owner: owner, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
			m.s.addrs[a] = x
			return x, nil
		}
		if a == r.Last {
			return rk.MeshAddress{}, fmt.Errorf("%v-%v: %w", r.First, r.Last, rk.ErrFull)
		}
	}
}

func (m mesh) Address(_ context.Context, owner rk.MeshOwner) (rk.MeshAddress, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, a := range m.s.addrs {
		if a.Owner == owner {
			return a, nil
		}
	}
	return rk.MeshAddress{}, fmt.Errorf("the address of %s %s: %w", owner.Kind, owner.ID, rk.ErrNotFound)
}

func (m mesh) Release(_ context.Context, owner rk.MeshOwner) error {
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
	return fmt.Errorf("the address of %s %s: %w", owner.Kind, owner.ID, rk.ErrNotFound)
}

func (m mesh) Addresses(context.Context) ([]rk.MeshAddress, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	out := make([]rk.MeshAddress, 0, len(m.s.addrs))
	for _, a := range m.s.addrs {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address.Less(out[j].Address) })
	return out, nil
}

func cloneCert(c rk.MeshCertificate) rk.MeshCertificate {
	c.Groups = append([]string(nil), c.Groups...)
	if c.RevokedAt != nil {
		at := *c.RevokedAt
		c.RevokedAt = &at
	}
	return c
}

func (m mesh) PutCertificate(_ context.Context, c rk.MeshCertificate) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	if c.Fingerprint == "" || c.Owner.Kind == "" {
		return fmt.Errorf("a certificate needs a fingerprint and an owner: %w", rk.ErrInvalid)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if _, ok := m.s.certs[c.Fingerprint]; ok {
		return fmt.Errorf("certificate %s: %w", c.Fingerprint, rk.ErrExists)
	}
	m.s.certs[c.Fingerprint] = cloneCert(c)
	return nil
}

func (m mesh) Certificate(_ context.Context, fp string) (rk.MeshCertificate, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	c, ok := m.s.certs[fp]
	if !ok {
		return c, fmt.Errorf("certificate %s: %w", fp, rk.ErrNotFound)
	}
	return cloneCert(c), nil
}

// certCursor is "<unix nanos of NotBefore>/<fingerprint>", as the store's.
func certCursor(c rk.MeshCertificate) string {
	return strconv.FormatInt(c.NotBefore.UnixNano(), 10) + "/" + c.Fingerprint
}

// newer orders certificates newest first, then by fingerprint.
func newer(a, b rk.MeshCertificate) bool {
	if !a.NotBefore.Equal(b.NotBefore) {
		return a.NotBefore.After(b.NotBefore)
	}
	return a.Fingerprint > b.Fingerprint
}

func (m mesh) Certificates(_ context.Context, q rk.MeshCertQuery) (rk.MeshCertPage, error) {
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	var after *rk.MeshCertificate
	if q.After != "" {
		ns, fp, ok := strings.Cut(q.After, "/")
		n, err := strconv.ParseInt(ns, 10, 64)
		if !ok || err != nil {
			return rk.MeshCertPage{}, fmt.Errorf("the cursor %q: %w", q.After, rk.ErrInvalid)
		}
		after = &rk.MeshCertificate{NotBefore: time.Unix(0, n), Fingerprint: fp}
	}
	m.s.mu.Lock()
	var all []rk.MeshCertificate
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
	var pg rk.MeshCertPage
	if len(all) > limit {
		all = all[:limit]
		pg.Next = certCursor(all[limit-1])
	}
	pg.Certificates = all
	return pg, nil
}

func (m mesh) Claim(_ context.Context, fp, principal string) (rk.MeshCertificate, error) {
	if err := m.b.failing(); err != nil {
		return rk.MeshCertificate{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	c, ok := m.s.certs[fp]
	if !ok {
		return c, fmt.Errorf("certificate %s: %w", fp, rk.ErrNotFound)
	}
	switch c.Principal {
	case "":
		c.Principal = principal
		m.s.certs[fp] = c
	case principal:
	default:
		return rk.MeshCertificate{}, fmt.Errorf("certificate %s is another's: %w", fp, rk.ErrExists)
	}
	return cloneCert(c), nil
}

func (m mesh) Revoke(_ context.Context, fps []string, at time.Time, by, reason string) ([]rk.MeshCertificate, error) {
	if err := m.b.failing(); err != nil {
		return nil, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []rk.MeshCertificate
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

func (m mesh) Blocklist(_ context.Context, now time.Time) ([]rk.MeshCertificate, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []rk.MeshCertificate
	for _, c := range m.s.certs {
		if c.RevokedAt != nil && c.NotAfter.After(now) {
			out = append(out, cloneCert(c))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fingerprint < out[j].Fingerprint })
	return out, nil
}

func cloneInvite(i rk.MeshInvite) rk.MeshInvite {
	i.TokenHash = append([]byte(nil), i.TokenHash...)
	if i.Host != nil {
		h := *i.Host
		i.Host = &h
	}
	return i
}

func (m mesh) PutInvite(_ context.Context, inv rk.MeshInvite) error {
	if err := m.b.failing(); err != nil {
		return err
	}
	if len(inv.TokenHash) == 0 || (inv.Kind != "person" && inv.Kind != "host") || inv.Uses < 0 {
		return fmt.Errorf("an invite needs a token hash, a kind of person or host, and uses: %w", rk.ErrInvalid)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, o := range m.s.invites {
		if o.ID == inv.ID || bytes.Equal(o.TokenHash, inv.TokenHash) {
			return fmt.Errorf("invite: %w", rk.ErrExists)
		}
	}
	m.s.invites[inv.ID] = cloneInvite(inv)
	return nil
}

func (m mesh) Invite(_ context.Context, id [16]byte) (rk.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	i, ok := m.s.invites[id]
	if !ok {
		return i, fmt.Errorf("invite: %w", rk.ErrNotFound)
	}
	return cloneInvite(i), nil
}

func (m mesh) InviteByToken(_ context.Context, h []byte) (rk.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	for _, i := range m.s.invites {
		if bytes.Equal(i.TokenHash, h) {
			return cloneInvite(i), nil
		}
	}
	return rk.MeshInvite{}, fmt.Errorf("invite: %w", rk.ErrNotFound)
}

func (m mesh) UseInvite(_ context.Context, id [16]byte, now time.Time) (rk.MeshInvite, error) {
	if err := m.b.failing(); err != nil {
		return rk.MeshInvite{}, err
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	i, ok := m.s.invites[id]
	if !ok || i.Uses <= 0 || !i.ExpiresAt.After(now) {
		return rk.MeshInvite{}, fmt.Errorf("invite: %w", rk.ErrNotFound)
	}
	i.Uses--
	m.s.invites[id] = i
	return cloneInvite(i), nil
}

func (m mesh) Invites(_ context.Context, now time.Time) ([]rk.MeshInvite, error) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var out []rk.MeshInvite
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
		return fmt.Errorf("invite: %w", rk.ErrNotFound)
	}
	delete(m.s.invites, id)
	return nil
}
