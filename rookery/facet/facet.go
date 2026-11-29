// Package facet is how Rookery's facets are registered. Each facet lives
// in a package of its own that registers a Module from init; package
// facet/all imports them all, and `rookery serve` publishes whatever is
// registered. A later phase adds a facet by adding its package and one
// import line to facet/all, without touching the wiring.
package facet

import (
	"context"
	"encoding/hex"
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
	"github.com/aiviarium/rookery/rookery/provision"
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
	// Hub is node rookery at the hub while this server leads, for calls
	// to hosts' facets; nil otherwise.
	Hub func() *node.Node
	// Plugins are the plugins profiles can use, by id: the built-in ones
	// and those installed from sources. Nil: the built-in ones.
	Plugins func(ctx context.Context) (map[string]*provision.Plugin, error)
	// Web publishes the web modules Rookery's facets ship (the console's),
	// or is nil on a server that serves none.
	Web WebModules
	// Runtime runs plugins' host and client halves; nil when it is off.
	Runtime PluginRuntime
	// Webhooks are the plugins' webhooks; nil without the platform's
	// parts.
	Webhooks Webhooks
	// StateDir is where rookery serve keeps files, such as the plugins'
	// folders the runtime runs; "" keeps none.
	StateDir string
}

// AvailablePlugins are the plugins profiles can use.
func (d Deps) AvailablePlugins(ctx context.Context) (map[string]*provision.Plugin, error) {
	if d.Plugins != nil {
		return d.Plugins(ctx)
	}
	return provision.Builtin()
}

// Catalogue is what profiles can hold now.
func (d Deps) Catalogue(ctx context.Context) (provision.Catalogue, map[string]*provision.Plugin, error) {
	p, err := d.AvailablePlugins(ctx)
	if err != nil {
		return provision.Catalogue{}, nil, err
	}
	return provision.NewCatalogue(p), p, nil
}

// HubNode is node rookery at the hub, or an unavailable error while this
// server does not lead.
func (d Deps) HubNode() (*node.Node, error) {
	if d.Hub != nil {
		if n := d.Hub(); n != nil {
			return n, nil
		}
	}
	return nil, api.Fail(14, "rookery.not_leading", "this server does not hold the hub link; try again")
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
	// Jobs are the job kinds the facet's work runs as, registered once
	// per server; nil: none.
	Jobs func(d Deps) []Job
}

// Job is a job kind and its handler.
type Job struct {
	Kind    string
	Handler api.JobHandler
	Options api.HandlerOptions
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

// Jobs are the job kinds of every registered facet.
func Jobs(d Deps) []Job {
	var out []Job
	for _, m := range Modules() {
		if m.Jobs != nil {
			out = append(out, m.Jobs(d)...)
		}
	}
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

// HostResource is a host's resource for grants: host://<32 hex digits>.
func HostResource(id [16]byte) string { return "host://" + hex.EncodeToString(id[:]) }

// HostLevel is a caller's level on a host: manage on the local socket and
// for administrators and ops (whose groups the hub forwards), else the
// grants on host://<hex>, and at least view for whoever reaches the
// facet that asks.
func (d Deps) HostLevel(ctx context.Context, id [16]byte, c Caller) api.Level {
	if c.Local {
		return api.LevelManage
	}
	for _, g := range c.Groups {
		if g == "group:admin" || g == "group:ops" {
			return api.LevelManage
		}
	}
	l, err := d.Platform.Access().Level(ctx, c.Principal, HostResource(id))
	if err != nil || l < api.LevelView {
		return api.LevelView
	}
	return l
}

// PluginRuntime runs plugins' host and client halves: the extension host
// and its plugin manager. It is nil when the runtime is off (no Bun).
type PluginRuntime interface {
	// Install installs or updates the plugin in dir, from a source at a
	// commit, and starts it.
	Install(ctx context.Context, dir, source, commit string) error
	Uninstall(ctx context.Context, id string) error
	SetEnabled(ctx context.Context, id string, on bool) error
	// State is a plugin's state in the runtime; ok is false for one it
	// does not hold.
	State(ctx context.Context, id string) (st RuntimePlugin, ok bool, err error)
}

// RuntimePlugin is a plugin as the runtime runs it.
type RuntimePlugin struct {
	Enabled bool
	Active  bool
	Problem string
	Facets  []string
}

// Webhooks are the webhooks plugins declare, served on /hooks.
type Webhooks interface {
	List(ctx context.Context) ([]Webhook, error)
	// SetSecret sets a webhook's secret; api.ErrNotFound for one not
	// declared.
	SetSecret(ctx context.Context, plugin, name string, secret []byte) error
}

// Webhook is one webhook.
type Webhook struct {
	Plugin, Name, Path string
	Ready, HasSecret   bool
	Deliveries         []WebhookDelivery
}

// WebhookDelivery is one delivery of a webhook.
type WebhookDelivery struct {
	At     time.Time
	Status int
}
