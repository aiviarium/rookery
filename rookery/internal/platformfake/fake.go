// Package platformfake is an in-memory rk.State for the domain's
// tests. It runs the same checks (platform/api/apitest) as the store on
// Postgres, so the two behave alike. Handles from Open share one backend,
// as servers on one database do.
package platformfake

import (
	"context"
	"crypto/rand"
	"fmt"
	"github.com/aiviarium/rookery/platform/api"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Backend is the shared state, like one database.
type Backend struct {
	mu     sync.Mutex
	hosts  map[[16]byte]rk.Host
	links  map[string]rk.HubLink
	grants map[[2]string]string
	leader *lease
	subs   map[chan struct{}]struct{}
	mesh   *meshState
	// Facilities hold jobs, topics, people and the rest, shared by the
	// handles like the hosts; tests may tune its JobOptions.
	Facilities *apitest.FakeBackend
	// Fail, if set, is returned by every call that changes something.
	Fail error
}

// New returns an empty backend.
func New() *Backend {
	return &Backend{hosts: map[[16]byte]rk.Host{}, links: map[string]rk.HubLink{}, grants: map[[2]string]string{}, subs: map[chan struct{}]struct{}{},
		Facilities: apitest.NewFake()}
}

// Open returns a handle, as a second process on the same database.
func (b *Backend) Open() api.Platform { return &Platform{b: b, Fake: b.Facilities.Open()} }

// Platform is one handle.
type Platform struct {
	b *Backend
	*apitest.Fake
}

func (p *Platform) Hosts() rk.Hosts       { return hosts{p.b} }
func (p *Platform) HubLinks() rk.HubLinks { return links{p.b} }
func (p *Platform) Grants() rk.Grants     { return grants{p.b} }
func (p *Platform) Leader() rk.Leader     { return leader{p.b} }
func (p *Platform) Changes() rk.Changes   { return p.b }
func (p *Platform) Close()                {}

// Subscribe implements rk.Changes.
func (b *Backend) Subscribe(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	go func() {
		<-ctx.Done()
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}()
	return ch
}

// changed tells subscribers; called with mu held.
func (b *Backend) changed() {
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (b *Backend) lock() (func(), error) {
	b.mu.Lock()
	if b.Fail != nil {
		err := b.Fail
		b.mu.Unlock()
		return nil, err
	}
	return b.mu.Unlock, nil
}

// ---- hosts

type hosts struct{ b *Backend }

func (x hosts) List(_ context.Context, q rk.HostQuery) (rk.HostPage, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	var all []rk.Host
	for _, h := range x.b.hosts {
		if q.Text != "" && !strings.Contains(strings.ToLower(h.Name), strings.ToLower(q.Text)) {
			continue
		}
		if len(q.Types) > 0 && !hasType(q.Types, h.Type) {
			continue
		}
		if !hasLabels(h.Labels, q.Labels) || (q.After != "" && h.Name <= q.After) {
			continue
		}
		all = append(all, clone(h))
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	var p rk.HostPage
	if len(all) > limit {
		all = all[:limit]
		p.Next = all[limit-1].Name
	}
	p.Hosts = all
	return p, nil
}

func hasType(ts []rk.HostType, t rk.HostType) bool {
	for _, x := range ts {
		if x == t {
			return true
		}
	}
	return false
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func clone(h rk.Host) rk.Host {
	l := map[string]string{}
	for k, v := range h.Labels {
		l[k] = v
	}
	h.Labels = l
	return h
}

func (x hosts) Get(_ context.Context, id [16]byte) (rk.Host, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	h, ok := x.b.hosts[id]
	if !ok {
		return h, fmt.Errorf("host: %w", rk.ErrNotFound)
	}
	return clone(h), nil
}

func (x hosts) GetByName(_ context.Context, name string) (rk.Host, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	for _, h := range x.b.hosts {
		if h.Name == name {
			return clone(h), nil
		}
	}
	return rk.Host{}, fmt.Errorf("host %s: %w", name, rk.ErrNotFound)
}

func (x hosts) Create(_ context.Context, h rk.Host) (rk.Host, error) {
	unlock, err := x.b.lock()
	if err != nil {
		return h, err
	}
	defer unlock()
	if h.Name == "" || !h.Type.Valid() {
		return h, fmt.Errorf("a host needs a name and a type: %w", rk.ErrInvalid)
	}
	for _, o := range x.b.hosts {
		if o.Name == h.Name {
			return h, fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
		}
	}
	if h.ID == ([16]byte{}) {
		h.ID = uuidV7()
	}
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	}
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	x.b.hosts[h.ID] = clone(h)
	x.b.changed()
	return h, nil
}

func (x hosts) Update(_ context.Context, h rk.Host) (rk.Host, error) {
	unlock, err := x.b.lock()
	if err != nil {
		return h, err
	}
	defer unlock()
	if h.Name == "" {
		return h, fmt.Errorf("a host needs a name: %w", rk.ErrInvalid)
	}
	o, ok := x.b.hosts[h.ID]
	if !ok {
		return h, fmt.Errorf("host: %w", rk.ErrNotFound)
	}
	for id, other := range x.b.hosts {
		if id != h.ID && other.Name == h.Name {
			return h, fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
		}
	}
	o.Name, o.Labels = h.Name, h.Labels
	if o.Labels == nil {
		o.Labels = map[string]string{}
	}
	x.b.hosts[h.ID] = clone(o)
	x.b.changed()
	return clone(o), nil
}

func (x hosts) Remove(_ context.Context, id [16]byte) error {
	unlock, err := x.b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, ok := x.b.hosts[id]; !ok {
		return fmt.Errorf("host: %w", rk.ErrNotFound)
	}
	delete(x.b.hosts, id)
	x.b.changed()
	return nil
}

func (x hosts) Seen(_ context.Context, seen map[[16]byte]time.Time) (int, error) {
	unlock, err := x.b.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	for id, at := range seen {
		h, ok := x.b.hosts[id]
		if !ok || h.LastSeenAt != nil && !h.LastSeenAt.Before(at) {
			continue
		}
		at := at.UTC()
		h.LastSeenAt = &at
		x.b.hosts[id] = h
		n++
	}
	if n > 0 {
		x.b.changed()
	}
	return n, nil
}

func uuidV7() [16]byte {
	var u [16]byte
	_, _ = rand.Read(u[:])
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		u[i] = byte(ms >> (40 - 8*i))
	}
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	return u
}

// ---- hub links

type links struct{ b *Backend }

func (x links) List(_ context.Context) ([]rk.HubLink, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	out := []rk.HubLink{}
	for _, l := range x.b.links {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out, nil
}

func (x links) Get(_ context.Context, n string) (rk.HubLink, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	l, ok := x.b.links[n]
	if !ok {
		return l, fmt.Errorf("hub link of %s: %w", n, rk.ErrNotFound)
	}
	return l, nil
}

func (x links) Put(_ context.Context, l rk.HubLink) error {
	unlock, err := x.b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if l.Node == "" || l.SecretName == "" || len(l.Credential) == 0 {
		return fmt.Errorf("a hub link needs a node, a secret name and a credential: %w", rk.ErrInvalid)
	}
	for _, o := range x.b.links {
		if o.SecretName == l.SecretName && o.Node != l.Node {
			return fmt.Errorf("secret name %s is taken: %w", l.SecretName, rk.ErrExists)
		}
	}
	l.Credential = append([]byte{}, l.Credential...)
	l.CreatedAt = time.Now()
	x.b.links[l.Node] = l
	x.b.changed()
	return nil
}

func (x links) Remove(_ context.Context, n string) error {
	unlock, err := x.b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, ok := x.b.links[n]; !ok {
		return fmt.Errorf("hub link of %s: %w", n, rk.ErrNotFound)
	}
	delete(x.b.links, n)
	x.b.changed()
	return nil
}

// ---- grants

type grants struct{ b *Backend }

func (x grants) List(_ context.Context) ([]rk.Grant, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	out := []rk.Grant{}
	for k, l := range x.b.grants {
		out = append(out, rk.Grant{Principal: k[0], Facet: k[1], Level: l})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Principal != out[j].Principal {
			return out[i].Principal < out[j].Principal
		}
		return out[i].Facet < out[j].Facet
	})
	return out, nil
}

func (x grants) Put(_ context.Context, g rk.Grant) error {
	unlock, err := x.b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if g.Principal == "" || g.Facet == "" {
		return fmt.Errorf("a grant needs a principal and a facet: %w", rk.ErrInvalid)
	}
	switch g.Level {
	case "view", "use", "manage":
	default:
		return fmt.Errorf("level %q is not view, use or manage: %w", g.Level, rk.ErrInvalid)
	}
	x.b.grants[[2]string{g.Principal, g.Facet}] = g.Level
	x.b.changed()
	return nil
}

func (x grants) Remove(_ context.Context, g rk.Grant) error {
	unlock, err := x.b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	k := [2]string{g.Principal, g.Facet}
	if _, ok := x.b.grants[k]; !ok {
		return fmt.Errorf("grant of %s on %s: %w", g.Principal, g.Facet, rk.ErrNotFound)
	}
	delete(x.b.grants, k)
	x.b.changed()
	return nil
}

// ---- leader

type leader struct{ b *Backend }

type lease struct {
	b    *Backend
	lost chan struct{}
	once sync.Once
}

func (ls *lease) Lost() <-chan struct{} { return ls.lost }

func (ls *lease) Release() {
	ls.once.Do(func() {
		ls.b.mu.Lock()
		if ls.b.leader == ls {
			ls.b.leader = nil
		}
		ls.b.mu.Unlock()
		close(ls.lost)
	})
}

// Acquire polls every 10 ms, as a standby polls the database.
func (x leader) Acquire(ctx context.Context) (rk.Lease, error) {
	for {
		x.b.mu.Lock()
		if x.b.leader == nil {
			ls := &lease{b: x.b, lost: make(chan struct{})}
			x.b.leader = ls
			x.b.mu.Unlock()
			return ls, nil
		}
		x.b.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Depose ends the current leader's lease, as a broken connection would.
func (b *Backend) Depose() {
	b.mu.Lock()
	ls := b.leader
	b.mu.Unlock()
	if ls != nil {
		ls.Release()
	}
}

// Access wraps the facilities' grants so that a change to them is a
// change of the desired state, as the store's triggers make it.
func (p *Platform) Access() rk.Access { return access{Access: p.Fake.Access(), b: p.b} }

type access struct {
	rk.Access
	b *Backend
}

func (a access) tell(err error) error {
	if err == nil {
		a.b.mu.Lock()
		a.b.changed()
		a.b.mu.Unlock()
	}
	return err
}

func (a access) Grant(ctx context.Context, g rk.ResourceGrant) (rk.ResourceGrant, error) {
	out, err := a.Access.Grant(ctx, g)
	return out, a.tell(err)
}

func (a access) Revoke(ctx context.Context, resource, principal string) error {
	return a.tell(a.Access.Revoke(ctx, resource, principal))
}

func (a access) SetOwner(ctx context.Context, resource, principal string) error {
	return a.tell(a.Access.SetOwner(ctx, resource, principal))
}

func (a access) SetParent(ctx context.Context, resource, parent string) error {
	return a.tell(a.Access.SetParent(ctx, resource, parent))
}

func (a access) Forget(ctx context.Context, resource string) error {
	return a.tell(a.Access.Forget(ctx, resource))
}
