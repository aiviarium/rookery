// Package provisioners is the facet rookery.provisioners (interface
// rookery.provisioners@1): the facets at the hub that implement
// rookery.provisioner@1. A node publishes one for each provisioner type the
// features it was applied with offer, host.<id>.prov.<plugin>.<type>.
// Rookery stores no provisioners: a caller's level on one is its level on
// the node's host, and machines/store keeps which facet holds each
// machine.
package provisioners

import (
	"bytes"
	"context"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/provision"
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
		"Provisioners.check": session.HandlerFunc(f.check),
	})
}

// FacetName is the facet of a provisioner type a node offers:
// host.<hex>.prov.<plugin>.<type>.
func FacetName(nodeID, typ string) string {
	return nodeID + ".prov." + strings.Replace(typ, "/", ".", 1)
}

// TypeOf is the type, plugin/type, of a provisioner facet, or "".
func TypeOf(facetName string) string {
	_, rest, ok := strings.Cut(facetName, ".prov.")
	if !ok {
		return ""
	}
	plugin, typ, ok := strings.Cut(rest, ".")
	if !ok {
		// rookeryd names its facets <plugin>-<type> until it publishes
		// them with dots.
		if plugin, typ, ok = strings.Cut(rest, "-"); !ok {
			return ""
		}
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
// by name.
func Facets(n *node.Node) []string {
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
	return names
}

// Level is a caller's level on a provisioner facet: its level on the
// host whose node publishes it.
func Level(ctx context.Context, d facet.Deps, c api.Actor, facetName string) api.Level {
	if c.Local {
		return api.LevelManage
	}
	id := NodeOf(facetName)
	if id == nil {
		return api.LevelNone
	}
	return d.HostLevel(ctx, *id, c)
}

func (f *provisionersFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	held, err := store.Store{P: f.d.Platform}.Held(ctx)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	out := []any{}
	for _, name := range Facets(n) {
		l := Level(ctx, f.d, c, name)
		if l < api.LevelView {
			continue
		}
		m := map[string]any{"facet": name, "type": TypeOf(name), "label": name, "machines": uint64(held[name]),
			"level": f.t.Enum("Level." + l.String())}
		if id := NodeOf(name); id != nil {
			m["node"] = value.UUID(*id)
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if a, err := machine.NewClient(n, name).Describe(cctx); err == nil {
			m["label"] = a.Label
			if a.Description != "" {
				m["description"] = a.Description
			}
		}
		cancel()
		info, err := f.t.Struct("ProvisionerInfo", m)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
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
	if Level(ctx, f.d, f.d.Caller(ctx, call), name) < api.LevelView || n.Session() == nil || n.Session().PeerFacet(name) == nil {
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

// Dropped are the provisioner types of a node that hold machines and that
// the profile would no longer offer: applying it would strand them.
func Dropped(ctx context.Context, d facet.Deps, host [16]byte, p provision.Profile) ([]string, error) {
	held, err := store.Store{P: d.Platform}.Held(ctx)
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
