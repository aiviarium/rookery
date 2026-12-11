// Package provisioners is the facet rookery.provisioners (interface
// rookery.provisioners@1): the facets at the hub that implement
// rookery.provisioner@1. A nest publishes one for each provisioner type the
// features it was applied with offer, host.<id>.prov.<plugin>.<type>.
// Rookery stores no provisioners: a caller's level on one is its level on
// the node's host, and machines/store keeps which facet holds each
// machine.
package provisioners

import (
	"context"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.provisioners"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

type provisionersFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &provisionersFacet{d: d, t: sval.New(conform.Facet(interfaces.Provisioners, Name))}
	return conform.Bind(interfaces.Provisioners, Name, map[string]session.Handler{
		"Provisioners.list":  session.HandlerFunc(f.list),
		"Provisioners.get":   session.HandlerFunc(f.get),
		"Provisioners.check": session.HandlerFunc(f.check),
	})
}

// TypeOf is the type, plugin/type, of a provisioner facet, or "".
func TypeOf(facetName string) string {
	_, rest, ok := strings.Cut(facetName, ".prov.")
	if !ok {
		return ""
	}
	plugin, typ, ok := strings.Cut(rest, ".")
	if !ok {
		return ""
	}
	return plugin + "/" + typ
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

// Facets are the facets at the hub that implement rookery.provisioner@1,
// by name. A host built from an older release claims an earlier document
// of the interface, which the hub lists by name and version in its
// sparrow.interfaces annotation, so the claim is found by name.
func Facets(n *node.Node) []string {
	s := n.Session()
	if s == nil || s.PeerSchema() == nil {
		return nil
	}
	sc := s.PeerSchema().Schema()
	known := []compat.KnownDocument{{Hash: interfaces.Provisioner.Hash(), Name: interfaces.Provisioner.Name, Version: interfaces.Provisioner.Version}}
	res, err := compat.FacetsImplementing(sc, interfaces.Provisioner.Name, "^"+interfaces.Provisioner.Version, known)
	if err != nil {
		return nil
	}
	ids := map[uint64]bool{}
	for _, m := range res.Matches {
		ids[m.ID] = true
	}
	var names []string
	for _, f := range sc.Facets {
		if ids[f.ID] {
			names = append(names, f.Name)
		}
	}
	sort.Strings(names)
	return names
}

// Level is a caller's level on a provisioner facet: its level on the
// host whose node publishes it.
func Level(ctx context.Context, d facet.Deps, c rk.Actor, facetName string) rk.Level {
	if c.Local {
		return rk.LevelManage
	}
	id := NodeOf(facetName)
	if id == nil {
		return rk.LevelNone
	}
	return d.HostLevel(ctx, *id, c)
}

func (f *provisionersFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	held, err := store.Store{P: f.d.State}.Held(ctx)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	out := []any{}
	for _, name := range Facets(n) {
		info, ok, err := f.info(ctx, n, c, name, held)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// get is one provisioner, by its facet, as list gives it: not found for one the caller may not view.
func (f *provisionersFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	held, err := store.Store{P: f.d.State}.Held(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(Facets(n), name) {
		return nil, f.t.NotFound("provisioner", name)
	}
	info, ok, err := f.info(ctx, n, f.d.Caller(ctx, call), name, held)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, f.t.NotFound("provisioner", name)
	}
	return info, nil
}

// info is a provisioner facet as the caller sees it, and false where they may not view it.
func (f *provisionersFacet) info(ctx context.Context, n *node.Node, c rk.Actor, name string, held map[string]int) (any, bool, error) {
	l := Level(ctx, f.d, c, name)
	if l < rk.LevelView {
		return nil, false, nil
	}
	m := map[string]any{"facet": name, "type": TypeOf(name), "label": name, "machines": uint64(held[name]),
		"level": f.t.Enum("Level." + l.String())}
	if id := NodeOf(name); id != nil {
		m["node"] = value.UUID(*id)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if a, err := machine.NewClient(n, name).Describe(cctx); err == nil {
		m["label"] = a.Label
		if a.Description != "" {
			m["description"] = a.Description
		}
	}
	info, err := f.t.Struct("ProvisionerInfo", m)
	if err != nil {
		return nil, false, err
	}
	return info, true, nil
}

func (f *provisionersFacet) check(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	if Level(ctx, f.d, f.d.Caller(ctx, call), name) < rk.LevelView || n.Session() == nil || n.Session().PeerFacet(name) == nil {
		return nil, f.t.NotFound("provisioner", name)
	}
	h, err := machine.NewClient(n, name).Check(ctx)
	if err != nil {
		h = machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	return machine.HealthOut(f.t, h), nil
}

// Offered are the provisioner types a profile's features offer once it
// is applied, such as incus/container.
func Offered(cat provision.Catalogue, p provision.Profile) map[string]bool {
	out := map[string]bool{}
	if p.Type != provision.TypeNest {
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

// Dropped are the provisioner types of a nest that hold machines and that
// the profile would no longer offer: applying it would strand them.
func Dropped(ctx context.Context, d facet.Deps, host [16]byte, p provision.Profile) ([]string, error) {
	held, err := store.Store{P: d.State}.Held(ctx)
	if err != nil {
		return nil, err
	}
	var mine []string
	for name, k := range held {
		if id := NodeOf(name); k > 0 && id != nil && *id == host {
			mine = append(mine, TypeOf(name))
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
	var out []string
	for _, typ := range mine {
		if !offered[typ] {
			out = append(out, typ)
		}
	}
	sort.Strings(out)
	return out, nil
}
