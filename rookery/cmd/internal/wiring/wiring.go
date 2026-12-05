// Package wiring builds rookery serve's options the one way the rookery
// binary, webdev and the tests in cmd share: Rookery's modules and the
// platform's facets on node rookery.
package wiring

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// rookeryOwn are the facets Rookery serves itself (serve.Modules) from its
// own state, so node rookery builds the platform's without them.
var rookeryOwn = map[string]bool{"rookery.jobs": true, "rookery.access": true, "rookery.audit": true, "rookery.secrets": true}

// ServeOptions returns o with node rookery's facets: serve.Modules() and
// the platform's facets of p, with those of the parts when parts is not nil,
// except the four Rookery serves itself, and o.Identity behind
// rookery.users.
func ServeOptions(o serve.Options, p api.Platform, parts *runtime.Parts) serve.Options {
	o.Modules = serve.Modules()
	idp := o.Identity
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		fs, err := platformFacets(p, parts, d.Log, d.Caller, idp)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(fs, func(f *node.Facet) bool { return rookeryOwn[f.Def.Name] }), nil
	}
	return o
}

// PlatformFacets builds the platform's facets for a caller, with those of
// the parts when parts is not nil: on node rookery, and on the extension
// host's pipe for plugins' host halves.
func PlatformFacets(p api.Platform, parts *runtime.Parts, log *slog.Logger,
	caller func(context.Context, *session.ServerCall) rk.Actor) ([]*node.Facet, error) {
	return platformFacets(p, parts, log, caller, nil)
}

// platformFacets is PlatformFacets with the identity provider, which only
// node rookery's facets use: plugins never manage people.
func platformFacets(p api.Platform, parts *runtime.Parts, log *slog.Logger,
	caller func(context.Context, *session.ServerCall) rk.Actor, idp rk.IdentityProvider) ([]*node.Facet, error) {
	d := facets.Deps{Platform: p, Log: log, Caller: caller, Identity: idp}
	if parts != nil {
		d = parts.Deps(d)
	}
	return facets.Build(d)
}

// PipeFacets are the facets on the extension host's pipe: all the
// platform's (plugins' host halves still call its jobs, secrets and the
// rest until the runtime stops using the platform), and the read-only part of rookery.hosts, whose hosts' states nodes
// gives.
func PipeFacets(p api.Platform, parts *runtime.Parts, log *slog.Logger,
	caller func(context.Context, *session.ServerCall) rk.Actor, nodes facet.NodeStates) ([]*node.Facet, error) {
	fs, err := PlatformFacets(p, parts, log, caller)
	if err != nil {
		return nil, err
	}
	hv, err := hosts.BuildView(facet.Deps{State: p, Log: log, Caller: caller, Nodes: nodes}, facet.PluginMay)
	if err != nil {
		return nil, err
	}
	return append(fs, hv), nil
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

// Capture returns o with its PlatformFacets recording the node states
// serve passes them.
func (n *Nodes) Capture(o serve.Options) serve.Options {
	pf := o.PlatformFacets
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		n.mu.Lock()
		n.n = d.Nodes
		n.mu.Unlock()
		return pf(d)
	}
	return o
}
