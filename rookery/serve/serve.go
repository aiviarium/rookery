// Package serve is `rookery serve`: node rookery of the hub. It holds
// the hub link through hubctl and publishes node rookery's facets
// there. It also serves the local socket, for break-glass and local
// administration, to root and the rookery account only, whether or not
// the hub link is up. Two servers on one data directory are kept apart
// by the state, not by a lock of this package.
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

	"github.com/aiviarium/rookery/rookery/accessfacet"
	"github.com/aiviarium/rookery/rookery/accountsfacet"
	"github.com/aiviarium/rookery/rookery/auditfacet"
	"github.com/aiviarium/rookery/rookery/catalogue"
	"github.com/aiviarium/rookery/rookery/console"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/jobsfacet"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/machines"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/secretsfacet"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/services"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webbuild"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

// Options configure a Server.
type Options struct {
	State rk.State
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
	// MeshLeftovers says server.json still names the mesh an earlier
	// release ran, which the server asks the upgrade unit to take away.
	MeshLeftovers bool
	// Version is reported by the local status.
	Version string
	// Modules are Rookery's own facets of node rookery, usually Modules().
	Modules []facet.Module
	// Platform builds the platform's facets of node rookery, beside the
	// modules' own; nil publishes none.
	Platform func(facet.Deps) ([]*node.Facet, error)
	// HostStatusEvery is how often the server records when hosts were
	// last connected (default DefaultHostStatusEvery).
	HostStatusEvery time.Duration
	// HubURL is this server's hub address, which Server.move tells hosts.
	HubURL string
	// EdgeURL is the hub's URL on the edge, which host invites name;
	// "" without an edge.
	EdgeURL string
	// EdgeAddress is the edge's address, and EdgeName the hub's name on
	// it; "" without an edge.
	EdgeAddress, EdgeName string
	// RelayStatusFile is where the server's link to its relay writes its
	// status; "" when no relay carries the edge.
	RelayStatusFile string
	// HubPin answers the hex pin of the hub's key.
	HubPin func() (string, error)
	// LocalHub answers the hub's base URL on loopback, which this server's
	// own nest links to.
	LocalHub func() (string, error)
	// RehomeFile, when it exists, holds the hub address every host is
	// told to use; rookery serve drops it once every host has answered.
	RehomeFile string
	// MoveEvery is how often a server whose server.json names a mesh asks
	// again for its removal while an upgrade is under way (tests; default
	// MeshAskEvery).
	MoveEvery time.Duration
	// RehomeEvery is how often that file is looked for (tests; default
	// 2 seconds).
	RehomeEvery time.Duration
	// Background runs from the start until Run's ctx ends, beside the
	// hub link and the jobs: the platform parts' background work and the
	// extension host with the plugins. Their errors are logged.
	Background []func(ctx context.Context) error
	// Plugins are the plugins profiles can use (facet.Deps.Plugins); nil:
	// the built-in ones.
	Plugins func(ctx context.Context) (map[string]*provision.Plugin, error)
	// PluginManager, PluginRecords and StateDir are
	// facet.Deps' (rookery.plugins), which rookery/cmd wires in; nil
	// leaves them off.
	PluginManager facet.PluginManager
	PluginRecords facet.PluginRecords
	StateDir      string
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
	// Identity manages the identity provider's accounts (rookery.accounts);
	// nil: Rookery installed none.
	Identity rk.IdentityProvider
	// Docker says the server is a Docker install, whose nests make machines
	// with the Docker engine (rookery.setup.docker.docker_local_nest).
	Docker bool
	// IdentityStack says the server still keeps the identity stack of an
	// earlier release (rookery.server reports it).
	IdentityStack bool
	// IdentityMove moves the people of an earlier release's identity stack
	// into the built-in issuer (rookery.server); nil when there is none.
	IdentityMove facet.IdentityMover
	// MigrationResult is the invites a move kept, for the job the restart
	// after it cut short (rookery.server); nil keeps none.
	MigrationResult func() (rk.Values, error)
	// Upgrade is how the server asks to be upgraded; nil cannot.
	Upgrade *upgrade.Channel
	// Backup is where the files of a backup are; nil: none can be made.
	Backup *facet.Backup
	// AgentsEvery is how often the server looks for hosts that linked,
	// to read their rookeryd and update it when it is behind (default
	// hosts.AgentsEvery).
	AgentsEvery time.Duration
	Log         *slog.Logger
	// Problems keeps the last warnings and errors Log wrote
	// (rookery.server's problems); nil keeps none.
	Problems *logring.Ring
}

// Server is a running `rookery serve`.
type Server struct {
	o      Options
	log    *slog.Logger
	follow *facet.WebFollow

	mu    sync.Mutex
	ctrl  *hubctl.Controller
	since time.Time
	ready chan struct{}
}

// New makes a server.
func New(o Options) *Server {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Server{o: o, log: log, follow: &facet.WebFollow{}, ready: make(chan struct{})}
}

// Modules are Rookery's own facets of node rookery.
func Modules() []facet.Module {
	return []facet.Module{accessfacet.Module, accountsfacet.Module, auditfacet.Module, catalogue.Module, console.Module, hosts.Module, hosts.ReleaseModule, jobsfacet.Module, secretsfacet.Module,
		serverfacet.Module, pluginsfacet.Module, profiles.Module, provisioners.Module, machines.Module, services.Module, webfacet.Module}
}

// facets builds every facet of node rookery from its modules.
func (s *Server) facets(d facet.Deps) ([]*node.Facet, error) {
	var out []*node.Facet
	for _, m := range s.o.Modules {
		f, err := m.Build(d)
		if err != nil {
			return nil, fmt.Errorf("facet %s: %w", m.Name, err)
		}
		if f == nil {
			continue
		}
		out = append(out, f)
	}
	return out, nil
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
func (s *Server) Caller(ctx context.Context, call *session.ServerCall) rk.Actor {
	return s.caller(ctx, call)
}

// caller says who a call acts for: the principal the hub named on node
// rookery's hub session, and the local peer on any other session, which
// is a local socket session (the only other kind there is).
func (s *Server) caller(_ context.Context, call *session.ServerCall) rk.Actor {
	if c := s.controller(); c != nil && call.Session() == c.Session() {
		p, _ := call.Principal()
		g, _ := call.Groups()
		return rk.Actor{Principal: p, Groups: g}
	}
	return rk.Actor{Principal: "local", Local: true}
}

// Deps are what this server's facets and their jobs use.
func (s *Server) Deps() facet.Deps {
	plugins := s.o.Plugins
	if plugins == nil {
		plugins = pluginsfacet.Available(s.o.State, s.o.PluginRecords)
	}
	return facet.Deps{State: s.o.State, Log: s.log, Nodes: s, Caller: s.caller, HubURL: s.o.HubURL, EdgeURL: s.o.EdgeURL, EdgeAddress: s.o.EdgeAddress, EdgeName: s.o.EdgeName, HubPin: s.o.HubPin, Plugins: plugins,
		Runtime: s.o.PluginManager, PluginRecords: s.o.PluginRecords, StateDir: s.o.StateDir,
		Release: s.o.Release, ReleaseSource: s.o.ReleaseSource, Upgrade: s.o.Upgrade, Backup: s.o.Backup, Problems: s.o.Problems, ReleaseCheckEvery: s.o.ReleaseCheckEvery, AgentsEvery: s.o.AgentsEvery, RelayStatusFile: s.o.RelayStatusFile,
		Web: s.o.Web, WebDir: s.o.WebDir, WebFollow: s.follow, Identity: s.o.Identity, IdentityStack: s.o.IdentityStack, Docker: s.o.Docker, IdentityMove: s.o.IdentityMove, MigrationResult: s.o.MigrationResult,
		Hub: func() *node.Node {
			if c := s.controller(); c != nil {
				return c.NodeHandle()
			}
			return nil
		}}
}

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	deps := s.Deps()
	for _, m := range s.o.Modules {
		if m.Jobs == nil {
			continue
		}
		for _, j := range m.Jobs(deps) {
			s.o.State.Jobs().Handle(j.Kind, j.Handler, j.Options)
		}
	}
	facets, err := s.facets(deps)
	if err != nil {
		return err
	}
	if s.o.Platform != nil {
		pf, err := s.o.Platform(deps)
		if err != nil {
			return fmt.Errorf("the platform's facets: %w", err)
		}
		facets = append(facets, pf...)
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
	s.start(ctx, facets)
	return nil
}

// start holds the hub link and runs the background work, once, until ctx
// ends. It returns when all of it has stopped.
func (s *Server) start(ctx context.Context, facets []*node.Facet) {
	ho := s.o.Hub
	ho.State, ho.Dial, ho.BootstrapCredential, ho.Facets, ho.Log = s.o.State, s.o.Dial, s.o.BootstrapCredential, facets, s.log
	if ho.Session == nil {
		ho.Session = bulk.Configure // byte streams through node rookery
	}
	ctrl := hubctl.New(ho)
	s.mu.Lock()
	s.ctrl = ctrl
	s.mu.Unlock()
	var work sync.WaitGroup
	work.Add(5)
	go func() {
		defer work.Done()
		s.rehomeHosts(ctx)
	}()
	work.Add(1)
	go func() {
		defer work.Done()
		s.meshLeftovers(ctx)
	}()
	// The job runner first ends what a previous process left running.
	go func() {
		defer work.Done()
		if err := s.o.State.Jobs().Work(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("the job runner stopped", "err", err)
		}
	}()
	go func() {
		defer work.Done()
		s.recordHostStatus(ctx, ctrl)
	}()
	go func() {
		defer work.Done()
		hosts.Agents(ctx, s.Deps(), s.o.AgentsEvery)
	}()
	go func() {
		defer work.Done()
		if s.o.Release != nil {
			serverfacet.Watch(ctx, s.Deps(), s.o.ReleaseCheckEvery)
		}
	}()
	// An upgrade leaves a marker for the web build that follows it; this
	// is the first start on the new program, so it is taken now.
	work.Add(1)
	go func() {
		defer work.Done()
		s.followWebAfterUpgrade(ctx)
	}()
	for _, run := range s.o.Background {
		work.Add(1)
		go func() {
			defer work.Done()
			if err := run(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("a background part stopped", "err", err)
			}
		}()
	}
	go func() {
		select {
		case <-ctrl.Ready():
			s.mu.Lock()
			if s.since.IsZero() {
				s.since = time.Now()
			}
			select {
			case <-s.ready:
			default:
				close(s.ready)
			}
			s.mu.Unlock()
		case <-ctx.Done():
		}
	}()
	_ = ctrl.Run(ctx)
	work.Wait()
}

// followWebAfterUpgrade takes the web build along after an upgrade: when
// an upgrade left a marker and this server runs the version it names, the
// web source is fetched and the hub is switched to it. The marker goes
// either way, and a failure is logged so that it reaches `problems`.
func (s *Server) followWebAfterUpgrade(ctx context.Context) {
	m, err := webfacet.ReadFollowMarker(s.o.StateDir)
	if err != nil {
		s.log.Error("the web build after the upgrade: cannot read the marker", "err", err)
	}
	if m == nil {
		if err != nil {
			_ = webfacet.RemoveFollowMarker(s.o.StateDir)
		}
		return
	}
	if err := webfacet.RemoveFollowMarker(s.o.StateDir); err != nil {
		s.log.Warn("cannot remove the web build marker", "err", err)
	}
	if m.Version != s.o.Version {
		s.log.Info("the web build after the upgrade is for another version", "marker", m.Version, "running", s.o.Version)
		return
	}
	set, err := webfacet.SourceSet(ctx, s.Deps())
	if err != nil {
		s.log.Error("the web build after the upgrade: cannot read the web source", "err", err)
		return
	}
	if !set {
		s.log.Info("the web build after the upgrade: no web source is set, so none follows")
		return
	}
	digest, err := webfacet.FollowSource(ctx, s.Deps(), m.By)
	if err != nil {
		s.log.Error("the web build did not follow the server upgrade", "err", err)
		return
	}
	s.log.Info("the hub's web build followed the server upgrade", "digest", digest)
}

// LocalStatus is what the local socket's status method answers.
type LocalStatus struct {
	Leader   bool // always true; kept for the wire
	Linked   bool
	Revision uint64
	Commits  int
	Since    time.Time // when the hub link first came up
}

// Status reports this server's state.
func (s *Server) Status() LocalStatus {
	s.mu.Lock()
	st := LocalStatus{Leader: true, Since: s.since}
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
