// Package facet is how Rookery's facets are registered. Each facet lives
// in a package of its own that registers a Module from init; package
// facet/all imports them all, and `rookery serve` publishes whatever is
// registered. A later phase adds a facet by adding its package and one
// import line to facet/all, without touching the wiring.
package facet

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
)

// Deps is what a facet may use. New fields are added as facets need them;
// a facet takes only what it uses.
type Deps struct {
	Platform api.Platform
	Log      *slog.Logger
	// Nodes is the hub's view of the nodes Rookery registered, as its
	// watch reports them.
	Nodes NodeStates
	// Caller says who a call acts for.
	Caller func(ctx context.Context, call *session.ServerCall) Caller
	// Mesh is the mesh's certificate authority, or nil before it is
	// loaded (or on a server without a mesh).
	Mesh func() *authority.Authority
	// Web publishes the web modules Rookery's facets ship (the console's),
	// or is nil on a server that serves none.
	Web WebModules
}

// WebModules signs Rookery's own web modules and puts their files where
// the hub serves them.
type WebModules interface {
	// Publish returns the signed web-module entry of a module, for a
	// facet's web.modules.
	Publish(m WebModule) (cbor.Raw, error)
}

// WebModule is one of Rookery's web modules.
type WebModule struct {
	ID      string
	Version string
	HostAPI string
	Eager   bool
	File    []byte
}

// NodeStates reports nodes' states at the hub.
type NodeStates interface {
	// Node returns a node's state ("connected", "offline", "disabled")
	// and when it was last connected; ok is false for a node the hub has
	// not reported.
	Node(id string) (state string, lastSeen time.Time, ok bool)
}

// Caller is who a call acts for.
type Caller struct {
	// Principal is the acting principal the hub named (user:…, node:…),
	// or "local:<uid>" for the local socket.
	Principal string
	// Groups are the groups the hub holds for the principal, such as
	// group:admin.
	Groups []string
	// Local is set for a call on the local socket, from root or the
	// rookery account: break-glass, with every level.
	Local bool
}

// Module is one facet.
type Module struct {
	// Name is the facet's name, such as rookery.hosts.
	Name string
	// Build makes the facet. It is called once per published node (the
	// hub link and the local socket), so it must not start anything.
	Build func(d Deps) (*node.Facet, error)
}

var (
	mu      sync.Mutex
	modules = map[string]Module{}
)

// Register adds a module. A name registered twice is a programming error.
func Register(m Module) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := modules[m.Name]; dup {
		panic("facet: " + m.Name + " is registered twice")
	}
	modules[m.Name] = m
}

// Modules returns the registered modules by name.
func Modules() []Module {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Module, 0, len(modules))
	for _, m := range modules {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Build builds every registered facet.
func Build(d Deps) ([]*node.Facet, error) {
	var out []*node.Facet
	for _, m := range Modules() {
		f, err := m.Build(d)
		if err != nil {
			return nil, fmt.Errorf("facet %s: %w", m.Name, err)
		}
		if f.Def.Name != m.Name {
			return nil, fmt.Errorf("facet %s builds a facet named %s", m.Name, f.Def.Name)
		}
		out = append(out, f)
	}
	return out, nil
}
