// Package webmod publishes Rookery's own web modules (the console's) for
// its facets: it signs them with the web root key and writes their files
// into the hub's modules directory, where the hub serves them at
// /sparrow/mods/.
package webmod

import (
	"github.com/aiviarium/sparrow/go/cbor"

	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/rookery/facet"
)

// Publisher implements facet.WebModules.
type Publisher struct {
	Signer *plugins.Signer
	// Dir is the hub's modules directory; "" writes no files.
	Dir string
}

var _ facet.WebModules = (*Publisher)(nil)

// Publish signs a module and writes its file.
func (p *Publisher) Publish(m facet.WebModule) (cbor.Raw, error) {
	mod, err := p.Signer.SignOwn(plugins.OwnModule{ID: m.ID, Version: m.Version, HostAPI: m.HostAPI, Eager: m.Eager, File: m.File})
	if err != nil {
		return nil, err
	}
	if err := plugins.WriteModule(p.Dir, mod); err != nil {
		return nil, err
	}
	return mod.Entry, nil
}
