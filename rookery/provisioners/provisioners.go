// Package provisioners is the facet rookery.provisioners (interface
// rookery.provisioners@1): the provisioners registered in Rookery, each a
// name with settings and secrets for one implementation of
// rookery.provisioner@1 at the hub, such as those nodes offer for the
// features they were applied with (host.<id>.prov.<plugin>-<type>). A
// node's offers are registered by themselves, as <host>-<plugin>-<type>.
// Store keeps them, and the resources package's records too.
package provisioners

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Name is the facet's name.
const Name = "rookery.provisioners"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

type provisionersFacet struct {
	d facet.Deps
	t *sval.Types
	s Store
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &provisionersFacet{d: d, t: sval.New(conform.Facet(interfaces.Provisioners, Name)), s: Store{P: d.Platform}}
	return conform.Bind(interfaces.Provisioners, Name, map[string]session.Handler{
		"Provisioners.types":       session.HandlerFunc(f.types),
		"Provisioners.list":        session.HandlerFunc(f.list),
		"Provisioners.get":         session.HandlerFunc(f.get),
		"Provisioners.register":    session.HandlerFunc(f.register),
		"Provisioners.update":      session.HandlerFunc(f.update),
		"Provisioners.remove":      session.HandlerFunc(f.remove),
		"Provisioners.check":       session.HandlerFunc(f.check),
		"Provisioners.actions":     session.HandlerFunc(f.actions),
		"Provisioners.act":         session.HandlerFunc(f.act),
		"Provisioners.collections": session.HandlerFunc(f.collections),
	})
}

// Type is an implementation the hub has.
type Type struct {
	Facet string
	// Node is the host that offers it, when a node does.
	Node        *[16]byte
	Description value.Struct
}

// Types are the facets at the hub that implement rookery.provisioner@1,
// each with what its describe says, by facet name.
func Types(ctx context.Context, n *node.Node) []Type {
	s := n.Session()
	if s == nil || s.PeerSchema() == nil {
		return nil
	}
	want := interfaces.Provisioner.Hash()
	var names []string
	for _, f := range s.PeerSchema().Schema().Facets {
		if bytes.Equal(f.Implements, want) {
			names = append(names, f.Name)
		}
	}
	sort.Strings(names)
	var out []Type
	for _, name := range names {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		v, err := n.Call(cctx, name, "Provisioner.describe", nil)
		cancel()
		if err != nil {
			continue
		}
		d, ok := v.(value.Struct)
		if !ok {
			continue
		}
		out = append(out, Type{Facet: name, Description: d, Node: NodeOf(name)})
	}
	return out
}

// NodeOf is the host whose node publishes a facet host.<hex>.…, or nil.
func NodeOf(facetName string) *[16]byte {
	rest, ok := strings.CutPrefix(facetName, "host.")
	if !ok {
		return nil
	}
	h, _, ok := strings.Cut(rest, ".")
	if !ok {
		return nil
	}
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 16 {
		return nil
	}
	var id [16]byte
	copy(id[:], b)
	return &id
}

func (f *provisionersFacet) types(ctx context.Context, call *session.ServerCall) (any, error) {
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, t := range Types(ctx, n) {
		typ := t.Facet
		if d, err := f.t.Fields("ProvisionerDescription", t.Description); err == nil {
			typ = sval.String(d, "type")
		}
		m := map[string]any{"type": typ, "facet": t.Facet, "description": t.Description}
		if t.Node != nil {
			m["node"] = value.UUID(*t.Node)
		}
		pt, err := f.t.Struct("ProvisionerType", m)
		if err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	return out, nil
}

// Level is a caller's level on a provisioner or a resource: manage on the
// local socket, what the caller's groups give on rookery.provisioners
// (hubctl.RoleLevel: manage for administrators, use for ops), else the
// grants on the resource.
func Level(ctx context.Context, d facet.Deps, c api.Actor, uri string) api.Level {
	if c.Local {
		return api.LevelManage
	}
	l := hubctl.RoleLevel(c.Groups, "rookery.provisioners")
	if g, err := d.Platform.Access().Level(ctx, c.Principal, uri); err == nil && g > l {
		l = g
	}
	return l
}

// Sync registers the provisioners nodes offer that are not registered
// yet, each as <host>-<plugin>-<type>, and answers every record.
func Sync(ctx context.Context, d facet.Deps) ([]Record, error) {
	s := Store{P: d.Platform}
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	n, err := d.HubNode()
	if err != nil {
		return all, nil
	}
	have := map[string]bool{}
	names := map[string]bool{}
	for _, r := range all {
		have[r.Facet] = true
		names[strings.ToLower(r.Name)] = true
	}
	ts := sval.New(conform.Facet(interfaces.Provisioners, Name))
	types := Types(ctx, n)
	offered := map[string]bool{}
	for _, t := range types {
		offered[t.Facet] = true
	}
	// A node's provisioner goes when its node is connected and no longer
	// offers it, unless it holds resources.
	held, err := s.Held(ctx)
	if err != nil {
		return nil, err
	}
	kept := all[:0]
	for _, r := range all {
		if r.Auto && r.Node != nil && !offered[r.Facet] && held[r.ID] == 0 && d.Nodes != nil {
			if st, _, ok := d.Nodes.Node("host." + hex.EncodeToString(r.Node[:])); ok && st == "connected" && !appliedOffers(ctx, d, *r.Node)[r.Type] {
				if err := s.Delete(ctx, r.ID); err != nil {
					return nil, err
				}
				_ = d.Platform.Access().Forget(ctx, ProvisionerURI(r.ID))
				delete(have, r.Facet)
				if d.Log != nil {
					d.Log.Info("a node no longer offers a provisioner", "name", r.Name, "facet", r.Facet)
				}
				continue
			}
		}
		kept = append(kept, r)
	}
	all = kept
	for _, t := range types {
		if t.Node == nil || have[t.Facet] {
			continue
		}
		desc, err := machine.DescriptionIn(ts, t.Description)
		if err != nil {
			continue
		}
		h, err := d.Platform.Hosts().Get(ctx, *t.Node)
		if err != nil {
			continue
		}
		base := h.Name + "-" + strings.ReplaceAll(desc.Type, "/", "-")
		name := base
		for i := 2; names[strings.ToLower(name)]; i++ {
			name = base + "-" + strconv.Itoa(i)
		}
		node := *t.Node
		r := Record{ID: NewID(), Name: name, Type: desc.Type, Facet: t.Facet, Node: &node, Settings: map[string]any{}, Auto: true,
			CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
		if err := s.Put(ctx, r); err != nil {
			return nil, err
		}
		names[strings.ToLower(name)] = true
		all = append(all, r)
		if d.Log != nil {
			d.Log.Info("registered a node's provisioner", "name", name, "facet", t.Facet)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

func (f *provisionersFacet) info(ctx context.Context, r Record, level api.Level, held int) (value.Struct, error) {
	secrets := []any{}
	set, err := f.s.SecretNames(ctx, r.ID)
	if err != nil {
		return value.Struct{}, err
	}
	declared := map[string]bool{}
	if d := f.describeCached(ctx, r); d != nil {
		for _, sd := range d.Secrets {
			declared[sd.Name] = true
			secrets = append(secrets, f.t.MustStruct("SecretSet", map[string]any{"name": sd.Name, "set": set[sd.Name]}))
		}
	}
	var extra []string
	for n := range set {
		if !declared[n] {
			extra = append(extra, n)
		}
	}
	sort.Strings(extra)
	for _, n := range extra {
		secrets = append(secrets, f.t.MustStruct("SecretSet", map[string]any{"name": n, "set": true}))
	}
	m := map[string]any{"id": value.UUID(r.ID), "name": r.Name, "type": r.Type, "facet": r.Facet,
		"settings": sval.ValuesOut(f.t, r.Settings), "secrets": secrets, "resources": uint64(held), "createdAt": r.CreatedAt,
		"level": f.t.Enum("Level." + level.String())}
	if r.Node != nil {
		m["node"] = value.UUID(*r.Node)
	}
	if r.Health != nil {
		hm := map[string]any{"state": f.t.Enum("ProvisionerState." + r.Health.State), "details": []any{}, "choices": map[string]any{}}
		if r.Health.Message != "" {
			hm["message"] = r.Health.Message
		}
		m["health"] = f.t.MustStruct("Health", hm)
	}
	return f.t.Struct("ProvisionerInfo", m)
}

// describeCached asks the implementation what it is, briefly; nil when it
// does not answer.
func (f *provisionersFacet) describeCached(ctx context.Context, r Record) *machine.Description {
	n, err := f.d.HubNode()
	if err != nil || n.Session() == nil || n.Session().PeerFacet(r.Facet) == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d, err := machine.NewClient(n, r.Facet).Describe(ctx)
	if err != nil {
		return nil
	}
	return &d
}

func (f *provisionersFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	all, err := Sync(ctx, f.d)
	if err != nil {
		return nil, err
	}
	held, err := f.s.Held(ctx)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	out := []any{}
	for _, r := range all {
		l := Level(ctx, f.d, c, ProvisionerURI(r.ID))
		if l < api.LevelView {
			continue
		}
		info, err := f.info(ctx, r, l, held[r.ID])
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// lookup reads a provisioner id from the input and the caller's level.
func (f *provisionersFacet) lookup(ctx context.Context, call *session.ServerCall, v any, need api.Level) (Record, api.Level, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return Record{}, 0, f.t.Invalid([]string{"id"}, "a provisioner id is a UUID")
	}
	r, err := f.s.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return r, 0, f.t.NotFound("provisioner", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return r, 0, err
	}
	l := Level(ctx, f.d, f.d.Caller(ctx, call), ProvisionerURI(r.ID))
	if l < api.LevelView {
		return r, l, f.t.NotFound("provisioner", hex.EncodeToString(id[:]))
	}
	if l < need {
		return r, l, f.t.Error(status.PermissionDenied, "this needs "+need.String()+" on "+r.Name, "denied", "Denied",
			map[string]any{"resource": ProvisionerURI(r.ID), "need": f.t.Enum("Level." + need.String())})
	}
	return r, l, nil
}

func (f *provisionersFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	held, err := f.s.Held(ctx)
	if err != nil {
		return nil, err
	}
	return f.info(ctx, r, l, held[r.ID])
}

// validName is 1 to 63 letters, digits, - and _, starting with a letter
// or digit.
func validName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' || s[0] == '_' {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

func (f *provisionersFacet) register(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("Register", in)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(sval.String(m, "name"))
	if !validName(name) {
		return nil, f.t.Invalid([]string{"name"}, "a provisioner's name is 1 to 63 letters, digits, - and _")
	}
	all, err := Sync(ctx, f.d)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if strings.EqualFold(r.Name, name) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a provisioner named " + name + " exists"}
		}
	}
	fname := sval.String(m, "facet")
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	var desc *machine.Description
	for _, t := range Types(ctx, n) {
		if t.Facet == fname {
			d, err := machine.DescriptionIn(f.t, t.Description)
			if err != nil {
				return nil, err
			}
			desc = &d
		}
	}
	if desc == nil {
		return nil, f.t.NotFound("provisioner type", fname)
	}
	settings, err := sval.ValuesIn(f.t, m["settings"])
	if err != nil {
		return nil, f.t.Invalid([]string{"settings"}, err.Error())
	}
	if err := f.checkSettings(*desc, settings); err != nil {
		return nil, err
	}
	r := Record{ID: NewID(), Name: name, Type: desc.Type, Facet: fname, Node: NodeOf(fname), Settings: settings,
		CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	for k, v := range bytesMap(m["secrets"]) {
		if err := f.d.Platform.Secrets().Set(ctx, SecretKey(r.ID, k), v, f.d.Caller(ctx, call).Principal); err != nil {
			return nil, err
		}
	}
	if err := f.s.Put(ctx, r); err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = f.d.Platform.Access().SetOwner(ctx, ProvisionerURI(r.ID), c.Principal)
	}
	return f.info(ctx, r, api.LevelManage, 0)
}

// checkSettings holds settings to what the provisioner declares.
func (f *provisionersFacet) checkSettings(d machine.Description, settings api.Values) error {
	_, probs := machine.Arguments(machine.Kind{Kind: d.Type, Arguments: d.Settings}, settings)
	if len(probs) > 0 {
		path := append([]string{"settings"}, probs[0].Path[1:]...)
		return f.t.Invalid(path, probs[0].Message)
	}
	return nil
}

func bytesMap(v any) map[string][]byte {
	out := map[string][]byte{}
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			if b, ok := x.([]byte); ok {
				out[k] = b
			}
		}
	}
	return out
}

func (f *provisionersFacet) update(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("UpdateProvisioner", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	if v, ok := m["name"].(string); ok && v != r.Name {
		name := strings.TrimSpace(v)
		if !validName(name) {
			return nil, f.t.Invalid([]string{"name"}, "a provisioner's name is 1 to 63 letters, digits, - and _")
		}
		if o, err := f.s.ByName(ctx, name); err == nil && o.ID != r.ID {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a provisioner named " + name + " exists"}
		}
		r.Name = name
		r.Auto = false
	}
	if sv, ok := m["settings"]; ok && sv != nil {
		changes, err := sval.ValuesIn(f.t, sv)
		if err != nil {
			return nil, f.t.Invalid([]string{"settings"}, err.Error())
		}
		next := api.Values{}
		for k, v := range r.Settings {
			next[k] = v
		}
		for k, v := range changes {
			if v == nil {
				delete(next, k)
			} else {
				next[k] = v
			}
		}
		if d := f.describeCached(ctx, r); d != nil {
			if err := f.checkSettings(*d, next); err != nil {
				return nil, err
			}
		}
		r.Settings = next
	}
	if sv, ok := m["secrets"].(map[string]any); ok {
		for k, v := range sv {
			if b, ok := v.([]byte); ok {
				err = f.d.Platform.Secrets().Set(ctx, SecretKey(r.ID, k), b, f.d.Caller(ctx, call).Principal)
			} else {
				_, err = f.d.Platform.Secrets().Delete(ctx, SecretKey(r.ID, k))
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if nv, ok := m["node"].(value.UUID); ok {
		id := [16]byte(nv)
		if NodeOf(r.Facet) == nil || *NodeOf(r.Facet) != id {
			return nil, f.t.Invalid([]string{"node"}, "a provisioner is a node's only when its facet is on that node")
		}
		r.Node = &id
	}
	if err := f.s.Put(ctx, r); err != nil {
		return nil, err
	}
	held, err := f.s.Held(ctx)
	if err != nil {
		return nil, err
	}
	return f.info(ctx, r, api.LevelManage, held[r.ID])
}

func (f *provisionersFacet) remove(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, ok := in.(value.UUID)
	if !ok {
		return nil, f.t.Invalid([]string{"id"}, "a provisioner id is a UUID")
	}
	r, err := f.s.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, _, err := f.lookup(ctx, call, in, api.LevelManage); err != nil {
		return nil, err
	}
	held, err := f.s.Held(ctx)
	if err != nil {
		return nil, err
	}
	if n := held[r.ID]; n > 0 {
		msg := r.Name + " holds resources; destroy them first"
		return nil, f.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition",
			map[string]any{"reason": "provisioner.holds_resources", "message": msg, "fix": "rookery machine delete, or Resources.destroy"})
	}
	if err := f.s.Delete(ctx, r.ID); err != nil {
		return nil, err
	}
	_ = f.d.Platform.Access().Forget(ctx, ProvisionerURI(r.ID))
	return nil, nil
}

// Check asks a provisioner's implementation whether it can be used, with
// settings over the stored ones, and stores what it said.
func Check(ctx context.Context, d facet.Deps, r Record, over api.Values) (machine.Health, error) {
	s := Store{P: d.Platform}
	n, err := d.HubNode()
	if err != nil {
		return machine.Health{}, err
	}
	cfg, err := s.Config(ctx, r)
	if err != nil {
		return machine.Health{}, err
	}
	for k, v := range over {
		cfg.Settings[k] = v
	}
	var h machine.Health
	if n.Session() == nil || n.Session().PeerFacet(r.Facet) == nil {
		h = machine.Health{State: machine.Unreachable, Message: r.Facet + " is not at the hub: its node is offline or no longer offers it"}
	} else if h, err = machine.NewClient(n, r.Facet).Check(ctx, cfg); err != nil {
		h = machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	if len(over) == 0 {
		r.Health = &Health{State: h.State, Message: h.Message, At: time.Now().UTC().Truncate(time.Millisecond)}
		if err := s.Put(ctx, r); err != nil {
			return h, err
		}
	}
	return h, nil
}

func (f *provisionersFacet) check(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CheckRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelView)
	if err != nil {
		return nil, err
	}
	over, err := sval.ValuesIn(f.t, m["settings"])
	if err != nil {
		return nil, f.t.Invalid([]string{"settings"}, err.Error())
	}
	h, err := Check(ctx, f.d, r, over)
	if err != nil {
		return nil, err
	}
	return machine.HealthOut(f.t, h), nil
}

// actions: the engines here have no actions of their own yet; a
// provisioner's kinds have theirs on rookery.resources.
func (f *provisionersFacet) actions(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	if _, _, err := f.lookup(ctx, call, in, api.LevelView); err != nil {
		return nil, err
	}
	return []any{}, nil
}

func (f *provisionersFacet) act(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ActRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelView)
	if err != nil {
		return nil, err
	}
	return nil, f.t.NotFound("action", r.Name+" "+sval.String(m, "action"))
}

func (f *provisionersFacet) collections(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CollectionsRequest", in)
	if err != nil {
		return nil, err
	}
	if _, _, err := f.lookup(ctx, call, m["id"], api.LevelView); err != nil {
		return nil, err
	}
	return []any{}, nil
}

// Offered are the provisioner types a profile's features offer once it
// is applied, such as incus/container.
func Offered(cat provision.Catalogue, p provision.Profile) map[string]bool {
	out := map[string]bool{}
	if p.Type != provision.TypeNode {
		return out
	}
	for _, fu := range p.Features {
		f, ok := cat.Feature(fu.Feature)
		if !ok {
			continue
		}
		plugin, _, _ := strings.Cut(f.ID, "/")
		for _, o := range f.Offers {
			if !strings.Contains(o, "/") {
				o = plugin + "/" + o
			}
			out[o] = true
		}
	}
	return out
}

// Dropped are the provisioners of a node that hold resources and that
// the profile would no longer offer: applying it would strand them.
func Dropped(ctx context.Context, d facet.Deps, host [16]byte, p provision.Profile) ([]Record, error) {
	s := Store{P: d.Platform}
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	held, err := s.Held(ctx)
	if err != nil {
		return nil, err
	}
	var mine []Record
	for _, r := range all {
		if r.Node != nil && *r.Node == host && held[r.ID] > 0 {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return nil, nil
	}
	cat, _, err := d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	offered := Offered(cat, p)
	var out []Record
	for _, r := range mine {
		if !offered[r.Type] {
			out = append(out, r)
		}
	}
	return out, nil
}

// appliedOffers are the types a node's applied profile offers.
func appliedOffers(ctx context.Context, d facet.Deps, node [16]byte) map[string]bool {
	ps := profiles.Store{P: d.Platform}
	a, err := ps.Applied(ctx, node)
	if err != nil || a == nil {
		return map[string]bool{}
	}
	h, err := d.Platform.Hosts().Get(ctx, node)
	if err != nil {
		return map[string]bool{}
	}
	rec, err := ps.Revision(ctx, h, a.Revision)
	if err != nil {
		return map[string]bool{}
	}
	cat, _, err := d.Catalogue(ctx)
	if err != nil {
		return map[string]bool{}
	}
	return Offered(cat, rec.Profile)
}
