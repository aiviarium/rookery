// Package wiring builds rookery serve's options the one way the rookery
// binary, webdev and the tests in cmd share: Rookery's modules on node
// rookery, and the plugins' records and manager as rookery.plugins uses
// them.
package wiring

import "github.com/aiviarium/rookery/rookery/serve"

// ServeOptions returns o with node rookery's facets: serve.Modules().
func ServeOptions(o serve.Options) serve.Options {
	o.Modules = serve.Modules()
	return o
}
