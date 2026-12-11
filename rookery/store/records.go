package store

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/rk"
)

// The records are stored values of Rookery's namespace under these
// prefixes, one value each, apart from the values Rookery's parts keep.
const (
	hostsPrefix  = "records/hosts/"
	linksPrefix  = "records/hub-links/"
	grantsPrefix = "records/hub-grants/"
	pluginPrefix = "records/plugins/"
)

// Page sizes of Hosts.List.
const (
	DefaultPageLimit = 100
	MaxPageLimit     = 500
)

func key(k string) api.StorageKey {
	return api.StorageKey{Namespace: rk.RookeryNamespace, Scope: api.StorageGlobal, Key: k}
}

// get reads a record, or nil.
func (s *Store) get(ctx context.Context, k string) (api.Values, error) {
	e, err := s.p.Storage().Get(ctx, key(k))
	if err != nil || e == nil {
		return nil, err
	}
	v, ok := e.Value.(api.Values)
	if !ok {
		return nil, fmt.Errorf("store: %s is not a record", k)
	}
	return v, nil
}

// list reads every record under prefix, in key order.
func (s *Store) list(ctx context.Context, prefix string) ([]api.Values, error) {
	var out []api.Values
	after := ""
	for {
		es, next, err := s.p.Storage().List(ctx, api.StorageList{Namespace: rk.RookeryNamespace, Scope: api.StorageGlobal,
			Prefix: prefix, After: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			v, ok := e.Value.(api.Values)
			if !ok {
				return nil, fmt.Errorf("store: %s is not a record", e.Key)
			}
			out = append(out, v)
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
}

func (s *Store) put(ctx context.Context, k string, v api.Values) error {
	_, err := s.p.Storage().Set(ctx, key(k), v, nil)
	return err
}

// remove deletes a record and reports whether there was one.
func (s *Store) remove(ctx context.Context, k string) (bool, error) {
	return s.p.Storage().Delete(ctx, key(k), nil)
}

func str(v api.Values, k string) string { x, _ := v[k].(string); return x }

func when(v api.Values, k string) time.Time { x, _ := v[k].(time.Time); return x.UTC() }

func whenp(v api.Values, k string) *time.Time {
	x, ok := v[k].(time.Time)
	if !ok {
		return nil
	}
	x = x.UTC()
	return &x
}

func bytesOf(v api.Values, k string) []byte { x, _ := v[k].([]byte); return x }

// stamp is a time at the precision the records keep.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// ---- hosts

type hosts struct{ s *Store }

func hostKey(id [16]byte) string { return hostsPrefix + hex.EncodeToString(id[:]) }

func hostValues(h rk.Host) api.Values {
	labels := api.Values{}
	for k, v := range h.Labels {
		labels[k] = v
	}
	v := api.Values{"id": hex.EncodeToString(h.ID[:]), "name": h.Name, "type": string(h.Type), "labels": labels,
		"profileRevision": int64(h.ProfileRevision), "createdAt": h.CreatedAt}
	if h.LastSeenAt != nil {
		v["lastSeenAt"] = *h.LastSeenAt
	}
	return v
}

func hostOf(v api.Values) (rk.Host, error) {
	var h rk.Host
	b, err := hex.DecodeString(str(v, "id"))
	if err != nil || len(b) != len(h.ID) {
		return h, fmt.Errorf("store: a host record with id %q", str(v, "id"))
	}
	copy(h.ID[:], b)
	h.Name, h.Type = str(v, "name"), rk.HostType(str(v, "type"))
	h.Labels = map[string]string{}
	if l, ok := v["labels"].(api.Values); ok {
		for k, x := range l {
			h.Labels[k], _ = x.(string)
		}
	}
	rev, _ := v["profileRevision"].(int64)
	h.ProfileRevision = uint64(rev)
	h.CreatedAt, h.LastSeenAt = when(v, "createdAt"), whenp(v, "lastSeenAt")
	return h, nil
}

func (x hosts) all(ctx context.Context) ([]rk.Host, error) {
	vs, err := x.s.list(ctx, hostsPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]rk.Host, 0, len(vs))
	for _, v := range vs {
		h, err := hostOf(v)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (x hosts) List(ctx context.Context, q rk.HostQuery) (rk.HostPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	limit = min(limit, MaxPageLimit)
	all, err := x.all(ctx)
	if err != nil {
		return rk.HostPage{}, err
	}
	var p rk.HostPage
	text := strings.ToLower(q.Text)
hosts:
	for _, h := range all {
		if q.After != "" && h.Name <= q.After || text != "" && !strings.Contains(strings.ToLower(h.Name), text) || q.Only != nil && !q.Only[h.ID] {
			continue
		}
		if len(q.Types) > 0 && !containsType(q.Types, h.Type) {
			continue
		}
		for k, v := range q.Labels {
			if got, ok := h.Labels[k]; !ok || got != v {
				continue hosts
			}
		}
		if len(p.Hosts) == limit {
			p.Next = p.Hosts[limit-1].Name
			break
		}
		p.Hosts = append(p.Hosts, h)
	}
	return p, nil
}

func containsType(ts []rk.HostType, t rk.HostType) bool {
	for _, x := range ts {
		if x == t {
			return true
		}
	}
	return false
}

func (x hosts) Get(ctx context.Context, id [16]byte) (rk.Host, error) {
	v, err := x.s.get(ctx, hostKey(id))
	if err != nil {
		return rk.Host{}, err
	}
	if v == nil {
		return rk.Host{}, fmt.Errorf("host: %w", rk.ErrNotFound)
	}
	return hostOf(v)
}

func (x hosts) GetByName(ctx context.Context, name string) (rk.Host, error) {
	all, err := x.all(ctx)
	if err != nil {
		return rk.Host{}, err
	}
	for _, h := range all {
		if h.Name == name {
			return h, nil
		}
	}
	return rk.Host{}, fmt.Errorf("host %s: %w", name, rk.ErrNotFound)
}

// taken reports whether a host other than id has the name.
func (x hosts) taken(ctx context.Context, name string, id [16]byte) (bool, error) {
	h, err := x.GetByName(ctx, name)
	if errors.Is(err, rk.ErrNotFound) {
		return false, nil
	}
	return err == nil && h.ID != id, err
}

func (x hosts) Create(ctx context.Context, h rk.Host) (rk.Host, error) {
	if h.Name == "" || !h.Type.Valid() {
		return h, fmt.Errorf("a host needs a name and a type of managed, nest or workstation: %w", rk.ErrInvalid)
	}
	if h.ID == ([16]byte{}) {
		h.ID = newID()
	}
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now()
	}
	h.CreatedAt = stamp(h.CreatedAt)
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	if taken, err := x.taken(ctx, h.Name, h.ID); err != nil || taken {
		if err == nil {
			err = fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
		}
		return h, err
	}
	zero := uint64(0)
	if _, err := x.s.p.Storage().Set(ctx, key(hostKey(h.ID)), hostValues(h), &zero); err != nil {
		if errors.Is(err, api.ErrConflict) {
			return h, fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
		}
		return h, err
	}
	x.s.changed()
	return h, nil
}

func (x hosts) Update(ctx context.Context, h rk.Host) (rk.Host, error) {
	if h.Name == "" {
		return h, fmt.Errorf("a host needs a name: %w", rk.ErrInvalid)
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	cur, err := x.Get(ctx, h.ID)
	if err != nil {
		return h, err
	}
	if taken, err := x.taken(ctx, h.Name, h.ID); err != nil || taken {
		if err == nil {
			err = fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
		}
		return h, err
	}
	cur.Name, cur.Labels = h.Name, h.Labels
	if cur.Labels == nil {
		cur.Labels = map[string]string{}
	}
	if err := x.s.put(ctx, hostKey(cur.ID), hostValues(cur)); err != nil {
		return h, err
	}
	x.s.changed()
	return cur, nil
}

func (x hosts) Remove(ctx context.Context, id [16]byte) error {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	had, err := x.s.remove(ctx, hostKey(id))
	if err != nil {
		return err
	}
	if !had {
		return fmt.Errorf("host: %w", rk.ErrNotFound)
	}
	x.s.changed()
	return nil
}

func (x hosts) Seen(ctx context.Context, seen map[[16]byte]time.Time) (int, error) {
	if len(seen) == 0 {
		return 0, nil
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	var sets []api.StorageSet
	for id, at := range seen {
		h, err := x.Get(ctx, id)
		if errors.Is(err, rk.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		at = stamp(at)
		if h.LastSeenAt != nil && !h.LastSeenAt.Before(at) {
			continue
		}
		h.LastSeenAt = &at
		sets = append(sets, api.StorageSet{Key: key(hostKey(id)), Value: hostValues(h)})
	}
	if len(sets) == 0 {
		return 0, nil
	}
	if _, err := x.s.p.Storage().SetMany(ctx, sets); err != nil {
		return 0, err
	}
	// A time that moves nothing is no change of the desired state.
	x.s.changed()
	return len(sets), nil
}

// newID is a UUIDv7.
func newID() [16]byte {
	var id [16]byte
	binary.BigEndian.PutUint64(id[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return id
}

// ---- hub links

type hubLinks struct{ s *Store }

func linkContext(node string) string { return "hub_links/" + node }

func (x hubLinks) of(v api.Values) (rk.HubLink, error) {
	l := rk.HubLink{Node: str(v, "node"), SecretName: str(v, "secretName"), CreatedAt: when(v, "createdAt")}
	cred, err := x.s.o.Key.Open(bytesOf(v, "credential"), linkContext(l.Node))
	if err != nil {
		return l, fmt.Errorf("hub link of %s: %w", l.Node, err)
	}
	l.Credential = cred
	return l, nil
}

func (x hubLinks) List(ctx context.Context) ([]rk.HubLink, error) {
	vs, err := x.s.list(ctx, linksPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]rk.HubLink, 0, len(vs))
	for _, v := range vs {
		l, err := x.of(v)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out, nil
}

func (x hubLinks) Get(ctx context.Context, node string) (rk.HubLink, error) {
	v, err := x.s.get(ctx, linksPrefix+node)
	if err != nil {
		return rk.HubLink{}, err
	}
	if v == nil {
		return rk.HubLink{}, fmt.Errorf("hub link of %s: %w", node, rk.ErrNotFound)
	}
	return x.of(v)
}

func (x hubLinks) Put(ctx context.Context, l rk.HubLink) error {
	// A node the hub's enrolment adopted has its credential in the hub's
	// secrets (enr-…), which Rookery keeps when it can read it.
	if l.Node == "" || l.SecretName == "" || len(l.Credential) == 0 && !strings.HasPrefix(l.SecretName, "enr-") {
		return fmt.Errorf("a hub link needs a node, a secret name and a credential: %w", rk.ErrInvalid)
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	all, err := x.List(ctx)
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.SecretName == l.SecretName && o.Node != l.Node {
			return fmt.Errorf("secret name %s is taken: %w", l.SecretName, rk.ErrExists)
		}
	}
	if err := x.s.put(ctx, linksPrefix+l.Node, api.Values{"node": l.Node, "secretName": l.SecretName,
		"credential": x.s.o.Key.Seal(l.Credential, linkContext(l.Node)), "createdAt": stamp(time.Now())}); err != nil {
		return err
	}
	x.s.changed()
	return nil
}

func (x hubLinks) Remove(ctx context.Context, node string) error {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	had, err := x.s.remove(ctx, linksPrefix+node)
	if err != nil {
		return err
	}
	if !had {
		return fmt.Errorf("hub link of %s: %w", node, rk.ErrNotFound)
	}
	x.s.changed()
	return nil
}

// ---- hub grants

type hubGrants struct{ s *Store }

func grantKey(g rk.Grant) string {
	return grantsPrefix + url.PathEscape(g.Principal) + "/" + url.PathEscape(g.Facet)
}

func (x hubGrants) List(ctx context.Context) ([]rk.Grant, error) {
	vs, err := x.s.list(ctx, grantsPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]rk.Grant, 0, len(vs))
	for _, v := range vs {
		out = append(out, rk.Grant{Principal: str(v, "principal"), Facet: str(v, "facet"), Level: str(v, "level")})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Principal != out[j].Principal {
			return out[i].Principal < out[j].Principal
		}
		return out[i].Facet < out[j].Facet
	})
	return out, nil
}

func (x hubGrants) Put(ctx context.Context, g rk.Grant) error {
	if g.Principal == "" || g.Facet == "" {
		return fmt.Errorf("a grant needs a principal and a facet: %w", rk.ErrInvalid)
	}
	switch g.Level {
	case "view", "use", "manage":
	default:
		return fmt.Errorf("level %q is not view, use or manage: %w", g.Level, rk.ErrInvalid)
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	if err := x.s.put(ctx, grantKey(g), api.Values{"principal": g.Principal, "facet": g.Facet, "level": g.Level}); err != nil {
		return err
	}
	x.s.changed()
	return nil
}

func (x hubGrants) Remove(ctx context.Context, g rk.Grant) error {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	had, err := x.s.remove(ctx, grantKey(g))
	if err != nil {
		return err
	}
	if !had {
		return fmt.Errorf("grant of %s on %s: %w", g.Principal, g.Facet, rk.ErrNotFound)
	}
	x.s.changed()
	return nil
}

// ---- installed plugins

// plugins are the installed plugins, as the plugin manager keeps them
// (pluginmanager.Store).
type plugins struct{ s *Store }

var _ pluginmanager.Store = plugins{}

func pluginValues(r pluginmanager.Record) api.Values {
	return api.Values{"id": r.ID, "dir": r.Dir, "source": r.Source, "commit": r.Commit, "version": r.Version,
		"manifest": r.Manifest, "definition": r.Definition, "enabled": r.Enabled, "problem": r.Problem,
		"installedAt": r.InstalledAt, "updatedAt": r.UpdatedAt}
}

func pluginOf(v api.Values) pluginmanager.Record {
	enabled, _ := v["enabled"].(bool)
	return pluginmanager.Record{ID: str(v, "id"), Dir: str(v, "dir"), Source: str(v, "source"), Commit: str(v, "commit"),
		Version: str(v, "version"), Manifest: bytesOf(v, "manifest"), Definition: bytesOf(v, "definition"), Enabled: enabled,
		Problem: str(v, "problem"), InstalledAt: when(v, "installedAt"), UpdatedAt: when(v, "updatedAt")}
}

func (p plugins) List(ctx context.Context) ([]pluginmanager.Record, error) {
	vs, err := p.s.list(ctx, pluginPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]pluginmanager.Record, 0, len(vs))
	for _, v := range vs {
		out = append(out, pluginOf(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (p plugins) Get(ctx context.Context, id string) (pluginmanager.Record, error) {
	v, err := p.s.get(ctx, pluginPrefix+id)
	if err != nil {
		return pluginmanager.Record{}, err
	}
	if v == nil {
		return pluginmanager.Record{}, fmt.Errorf("plugin %s: %w", id, rk.ErrNotFound)
	}
	return pluginOf(v), nil
}

func (p plugins) Put(ctx context.Context, r pluginmanager.Record) error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	at := stamp(time.Now())
	r.InstalledAt, r.UpdatedAt = at, at
	if old, err := p.s.get(ctx, pluginPrefix+r.ID); err != nil {
		return err
	} else if old != nil {
		r.InstalledAt = when(old, "installedAt")
	}
	return p.s.put(ctx, pluginPrefix+r.ID, pluginValues(r))
}

func (p plugins) Delete(ctx context.Context, id string) error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	_, err := p.s.remove(ctx, pluginPrefix+id)
	return err
}

func (p plugins) SetProblem(ctx context.Context, id, problem string) error {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	v, err := p.s.get(ctx, pluginPrefix+id)
	if err != nil || v == nil {
		return err
	}
	r := pluginOf(v)
	r.Problem, r.UpdatedAt = problem, stamp(time.Now())
	return p.s.put(ctx, pluginPrefix+id, pluginValues(r))
}
