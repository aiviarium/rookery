// Package wiring builds rookery serve's options the one way the rookery
// binary, webdev and the tests in cmd share: Rookery's modules and the
// platform's facets on node rookery.
package wiring

import (
	"context"
	"log/slog"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/serve"
)

// ServeOptions returns o with node rookery's facets: serve.Modules() and
// the platform's facets, with those of the parts when parts is not nil.
func ServeOptions(o serve.Options, parts *runtime.Parts) serve.Options {
	o.Modules = serve.Modules()
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return PlatformFacets(d.Platform, parts, d.Log, d.Caller)
	}
	return o
}

// PlatformFacets builds the platform's facets for a caller, with those of
// the parts when parts is not nil: on node rookery, and on the extension
// host's pipe for plugins' host halves.
func PlatformFacets(p api.Platform, parts *runtime.Parts, log *slog.Logger,
	caller func(context.Context, *session.ServerCall) api.Actor) ([]*node.Facet, error) {
	d := facets.Deps{Platform: p, Log: log, Caller: caller}
	if parts != nil {
		d = parts.Deps(d)
	}
	return facets.Build(d)
}
