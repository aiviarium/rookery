// Package wiring builds rookery serve's options the one way the rookery
// binary, webdev and the tests in cmd share: Rookery's modules on node
// rookery, and the facets on the extension host's pipe.
package wiring

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/auditfacet"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/jobsfacet"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/secretsfacet"
	"github.com/aiviarium/rookery/rookery/serve"
)

// ServeOptions returns o with node rookery's facets: serve.Modules().
func ServeOptions(o serve.Options) serve.Options {
	o.Modules = serve.Modules()
	return o
}

// PipeFacets are the facets on the extension host's pipe, all Rookery's:
// rookery.jobs, rookery.secrets and rookery.audit with the plugin caller
// rules, and the read-only part of rookery.hosts, whose hosts' states
// nodes gives.
func PipeFacets(st rk.State, log *slog.Logger,
	caller func(context.Context, *session.ServerCall) rk.Actor, nodes facet.NodeStates) ([]*node.Facet, error) {
	d := facet.Deps{State: st, Log: log, Caller: caller, Nodes: nodes}
	var out []*node.Facet
	for _, m := range []facet.Module{jobsfacet.Module, secretsfacet.Module, auditfacet.Module} {
		f, err := m.Build(d)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	hv, err := hosts.BuildView(d, facet.PluginMay)
	if err != nil {
		return nil, err
	}
	return append(out, hv), nil
}

// Nodes are the hub's node states once serve has built node rookery's
// facets, which carry them; none before.
type Nodes struct {
	mu sync.Mutex
	n  facet.NodeStates
}

// Node implements facet.NodeStates.
func (n *Nodes) Node(id string) (string, time.Time, bool) {
	n.mu.Lock()
	s := n.n
	n.mu.Unlock()
	if s == nil {
		return "", time.Time{}, false
	}
	return s.Node(id)
}

// Quarantined implements facet.NodeStates.
func (n *Nodes) Quarantined(id string) []hubctl.QuarantinedFacet {
	n.mu.Lock()
	s := n.n
	n.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.Quarantined(id)
}

// Capture returns o with its modules recording the node states serve
// passes them when it builds their facets.
func (n *Nodes) Capture(o serve.Options) serve.Options {
	ms := make([]facet.Module, len(o.Modules))
	for i, m := range o.Modules {
		build := m.Build
		m.Build = func(d facet.Deps) (*node.Facet, error) {
			n.mu.Lock()
			n.n = d.Nodes
			n.mu.Unlock()
			return build(d)
		}
		ms[i] = m
	}
	o.Modules = ms
	return o
}
