// Package provisioners is the facet rookery.provisioners (interface
// rookery.provisioners@1). So far it serves types: the implementations of
// rookery.provisioner@1 the hub has, such as those nodes offer for the
// features they were applied with (host.<id>.prov.<plugin>-<type>).
// Registering provisioners and the engines behind them come later.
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
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/sval"
)

// Name is the facet's name.
const Name = "rookery.provisioners"

func init() { facet.Register(facet.Module{Name: Name, Build: Build}) }

type provisionersFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &provisionersFacet{d: d, t: sval.New(conform.Facet(interfaces.Provisioners, Name))}
	return conform.Bind(interfaces.Provisioners, Name, map[string]session.Handler{
		"Provisioners.types": session.HandlerFunc(f.types),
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
		t := Type{Facet: name, Description: d}
		if rest, ok := strings.CutPrefix(name, "host."); ok {
			if h, _, ok := strings.Cut(rest, "."); ok {
				if b, err := hex.DecodeString(h); err == nil && len(b) == 16 {
					var id [16]byte
					copy(id[:], b)
					t.Node = &id
				}
			}
		}
		out = append(out, t)
	}
	return out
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
