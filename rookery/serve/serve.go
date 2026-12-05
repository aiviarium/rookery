// Package serve is `rookery serve`: node rookery of the hub. It waits for
// the leader lock, then holds the hub link through hubctl and publishes
// node rookery's facets there. It also serves the local socket, for
// break-glass and local administration, to root and the rookery account
// only, whether or not it leads.
package serve

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/console"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/machines"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/meshfacet"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/services"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webbuild"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

// Options configure a Server.
type Options struct {
	Platform api.Platform
	// Dial opens a connection to the hub.
	Dial hubctl.Dial
	// BootstrapCredential is the hub's bootstrap administrator credential.
	BootstrapCredential string
	// SocketPath is the local socket; "" serves none.
	SocketPath string
	// LocalUIDs may use the local socket besides root.
	LocalUIDs []uint32
	// Hub tunes the controller (intervals, timeouts); its Platform, Dial,
	// BootstrapCredential, Facets and Log are filled in.
	Hub hubctl.Options
	// Mesh, if set, runs the mesh's certificate authority.
	Mesh *MeshOptions
	// Version is reported by the local status.
	Version string
	// Modules are Rookery's own facets of node rookery, usually Modules().
	Modules []facet.Module
	// PlatformFacets builds the platform's facets (rookery.jobs and the
	// rest), which rookery/cmd wires in; nil publishes none.
	PlatformFacets FacetsFunc
	// HostStatusEvery is how often the leader records when hosts were
	// last connected (default DefaultHostStatusEvery).
	HostStatusEvery time.Duration
	// Leader runs while this server leads, beside the hub link and the
	// jobs: the platform parts' background work and the extension host
	// with the plugins. Their errors are logged.
	Leader []func(ctx context.Context) error
	// Plugins are the plugins profiles can use (facet.Deps.Plugins); nil:
	// the built-in ones.
	Plugins func(ctx context.Context) (map[string]*provision.Plugin, error)
	// PluginRuntime, PluginRecords, Webhooks and StateDir are
	// facet.Deps' (rookery.plugins), which rookery/cmd wires in; nil
	// leaves them off.
	PluginRuntime facet.PluginRuntime
	PluginRecords facet.PluginRecords
	Webhooks      facet.Webhooks
	StateDir      string
	// Identity manages the identity provider's accounts for
	// rookery.users, which PlatformFacets passes on; nil when the
	// provider is not one Rookery set up.
	Identity api.IdentityProvider
	// Release is the program hosts update their rookeryd to; nil offers
	// none and updates no host.
	Release *release.Release
	// ReleaseSource is where newer releases come from, and
	// ReleaseCheckEvery how often it is read (default serverfacet.CheckEvery).
	ReleaseSource     release.Source
	ReleaseCheckEvery time.Duration
	// Web keeps the web builds the hub serves (rookery.web); nil keeps
	// none. WebDir is the folder Hub.WebDir names, which the hub serves
	// instead of them.
	Web    *webbuild.Store
	WebDir string
	// Upgrade is how the server asks to be upgraded; nil cannot.
	Upgrade *upgrade.Channel
	// AgentsEvery is how often the leader looks for hosts that linked,
	// to read their rookeryd and update it when it is behind (default
	// hosts.AgentsEvery).
	AgentsEvery time.Duration
	Log         *slog.Logger
}

// FacetsFunc builds facets for a published node.
type FacetsFunc func(d facet.Deps) ([]*node.Facet, error)

// Server is a running `rookery serve`.
type Server struct {
	o   Options
	log *slog.Logger

	mu     sync.Mutex
	mesh   *authority.Authority
	ctrl   *hubctl.Controller
	leader bool
	since  time.Time
	ready  chan struct{}
}

// New makes a server.
func New(o Options) *Server {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Server{o: o, log: log, ready: make(chan struct{})}
}

// Modules are Rookery's own facets of node rookery.
func Modules() []facet.Module {
	return []facet.Module{console.Module, hosts.Module, hosts.ReleaseModule, serverfacet.Module, meshfacet.Module, pluginsfacet.Module, profiles.Module,
		provisioners.Module, machines.Module, services.Module, webfacet.Module}
}

// facets builds every facet of node rookery: the modules' and the
// platform's.
func (s *Server) facets(d facet.Deps) ([]*node.Facet, error) {
	var out []*node.Facet
	for _, m := range s.o.Modules {
		f, err := m.Build(d)
		if err != nil {
			return nil, fmt.Errorf("facet %s: %w", m.Name, err)
		}
		out = append(out, f)
	}
	if s.o.PlatformFacets == nil {
		return out, nil
	}
	more, err := s.o.PlatformFacets(d)
	if err != nil {
		return nil, fmt.Errorf("the platform's facets: %w", err)
	}
	return append(out, more...), nil
}

// Node implements facet.NodeStates through the current controller.
func (s *Server) Node(id string) (string, time.Time, bool) {
	if c := s.controller(); c != nil {
		return c.Node(id)
	}
	return "", time.Time{}, false
}

// Quarantined implements facet.NodeStates through the current controller.
func (s *Server) Quarantined(id string) []hubctl.QuarantinedFacet {
	if c := s.controller(); c != nil {
		return c.Quarantined(id)
	}
	return nil
}

func (s *Server) controller() *hubctl.Controller {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctrl
}

// Controller returns the hub controller while leading, else nil.
func (s *Server) Controller() *hubctl.Controller { return s.controller() }

// Ready is closed once this server leads and its first reconcile is done.
func (s *Server) Ready() <-chan struct{} { return s.ready }

// Caller says who a call on node rookery acts for, as the facets see it.
func (s *Server) Caller(ctx context.Context, call *session.ServerCall) api.Actor {
	return s.caller(ctx, call)
}

// caller says who a call acts for: the principal the hub named on node
// rookery's hub session, and the local peer on any other session, which
// is a local socket session (the only other kind there is).
func (s *Server) caller(_ context.Context, call *session.ServerCall) api.Actor {
	if c := s.controller(); c != nil && call.Session() == c.Session() {
		p, _ := call.Principal()
		g, _ := call.Groups()
		return api.Actor{Principal: p, Groups: g}
	}
	return api.Actor{Principal: "local", Local: true}
}

// Deps are what this server's facets and their jobs use.
func (s *Server) Deps() facet.Deps {
	plugins := s.o.Plugins
	if plugins == nil {
		plugins = pluginsfacet.Available(s.o.Platform, s.o.PluginRecords)
	}
	return facet.Deps{Platform: s.o.Platform, Log: s.log, Nodes: s, Caller: s.caller, Mesh: s.Mesh, Plugins: plugins,
		Runtime: s.o.PluginRuntime, PluginRecords: s.o.PluginRecords, Webhooks: s.o.Webhooks, StateDir: s.o.StateDir,
		Release: s.o.Release, ReleaseSource: s.o.ReleaseSource, Upgrade: s.o.Upgrade, ReleaseCheckEvery: s.o.ReleaseCheckEvery, AgentsEvery: s.o.AgentsEvery,
		Web: s.o.Web, WebDir: s.o.WebDir,
		Hub: func() *node.Node {
			if c := s.controller(); c != nil {
				return c.NodeHandle()
			}
			return nil
		}}
}

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	if err := s.loadMesh(ctx); err != nil {
		return fmt.Errorf("the mesh: %w", err)
	}
	deps := s.Deps()
	for _, m := range s.o.Modules {
		if m.Jobs == nil {
			continue
		}
		for _, j := range m.Jobs(deps) {
			s.o.Platform.Jobs().Handle(j.Kind, j.Handler, j.Options)
		}
	}
	facets, err := s.facets(deps)
	if err != nil {
		return err
	}
	if s.o.SocketPath != "" {
		lf, err := s.localFacet()
		if err != nil {
			return err
		}
		ln, err := s.listenLocal()
		if err != nil {
			return fmt.Errorf("the local socket %s: %w", s.o.SocketPath, err)
		}
		defer ln.Close()
		go s.serveLocal(ctx, ln, append(slices.Clip(facets), lf))
	}
	for ctx.Err() == nil {
		s.log.Info("waiting for the leader lock")
		lease, err := s.o.Platform.Leader().Acquire(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return fmt.Errorf("the leader lock: %w", err)
		}
		s.log.Info("leading")
		s.lead(ctx, lease, facets)
		lease.Release()
	}
	return nil
}

// lead holds the hub link while the lease lasts.
func (s *Server) lead(ctx context.Context, lease api.Lease, facets []*node.Facet) {
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-lease.Lost():
			s.log.Warn("lost the leader lock; dropping the hub link")
			cancel()
		case <-lctx.Done():
		}
	}()
	ho := s.o.Hub
	ho.Platform, ho.Dial, ho.BootstrapCredential, ho.Facets, ho.Log = s.o.Platform, s.o.Dial, s.o.BootstrapCredential, facets, s.log
	if ho.Session == nil {
		ho.Session = bulk.Configure // byte streams through node rookery
	}
	ctrl := hubctl.New(ho)
	go s.distribute(lctx)
	s.mu.Lock()
	s.ctrl, s.leader, s.since = ctrl, true, time.Now()
	s.mu.Unlock()
	// Only the leader runs jobs: it holds the hub link that the domain's
	// jobs need, and it first ends what a stopped leader left running.
	var work sync.WaitGroup
	work.Add(4)
	go func() {
		defer work.Done()
		if err := s.o.Platform.Jobs().Work(lctx); err != nil && lctx.Err() == nil {
			s.log.Error("the job runner stopped", "err", err)
		}
	}()
	go func() {
		defer work.Done()
		s.recordHostStatus(lctx, ctrl)
	}()
	go func() {
		defer work.Done()
		hosts.Agents(lctx, s.Deps(), s.o.AgentsEvery)
	}()
	go func() {
		defer work.Done()
		if s.o.Release != nil {
			serverfacet.Watch(lctx, s.Deps(), s.o.ReleaseCheckEvery)
		}
	}()
	for _, run := range s.o.Leader {
		work.Add(1)
		go func() {
			defer work.Done()
			if err := run(lctx); err != nil && lctx.Err() == nil {
				s.log.Error("a part of the leader stopped", "err", err)
			}
		}()
	}
	go func() {
		select {
		case <-ctrl.Ready():
			s.mu.Lock()
			select {
			case <-s.ready:
			default:
				close(s.ready)
			}
			s.mu.Unlock()
		case <-lctx.Done():
		}
	}()
	_ = ctrl.Run(lctx)
	cancel()
	work.Wait()
	s.mu.Lock()
	s.ctrl, s.leader = nil, false
	s.mu.Unlock()
}

// LocalStatus is what the local socket's status method answers.
type LocalStatus struct {
	Leader   bool
	Linked   bool
	Revision uint64
	Commits  int
	Since    time.Time
}

// Status reports this server's state.
func (s *Server) Status() LocalStatus {
	s.mu.Lock()
	st := LocalStatus{Leader: s.leader, Since: s.since}
	c := s.ctrl
	s.mu.Unlock()
	if c != nil {
		cs := c.Status()
		st.Linked, st.Revision, st.Commits = cs.Linked, cs.Revision, cs.Commits
	}
	return st
}

func (s *Server) listenLocal() (*pipe.Listener, error) {
	// The socket's directory is the rookery account's own; root and the
	// rookery account are let in by their peer credentials, checked on
	// every connection.
	return pipe.Listen(s.o.SocketPath, &pipe.ListenOptions{Mode: 0o660})
}

// allowed reports whether a local peer may use the socket.
func (s *Server) allowed(uid uint32) bool {
	if uid == 0 {
		return true
	}
	for _, u := range s.o.LocalUIDs {
		if u == uid {
			return true
		}
	}
	return false
}

func (s *Server) serveLocal(ctx context.Context, ln *pipe.Listener, facets []*node.Facet) {
	n := node.New(node.Options{ID: hubctl.RookeryNode, SchemaName: "rookery-local", Logger: s.log})
	for _, f := range facets {
		if _, err := n.Add(ctx, f); err != nil {
			s.log.Error("the local socket cannot publish a facet", "facet", f.Def.Name, "err", err)
			return
		}
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("the local socket stopped", "err", err)
			}
			return
		}
		cred, ok := conn.Peer()
		if !ok || !s.allowed(cred.UID) {
			s.log.Warn("refused a local connection", "uid", cred.UID, "pid", cred.PID)
			// Close lingers for the peer; the accept loop does not wait.
			go func() {
				_ = conn.Close(status.PermissionDenied, "only root and the rookery account may use this socket")
			}()
			continue
		}
		go func() {
			hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := n.Serve(hctx, conn, nil); err != nil {
				s.log.Debug("a local handshake failed", "err", err)
			}
		}()
	}
}
