// Package facet is what Rookery's facets of node rookery share. Each
// facet lives in a package of its own that exports a Module; the list
// rookery serve publishes is serve.Modules.
package facet

import (
	"context"
	"encoding/hex"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// Deps is what a facet may use. New fields are added as facets need them;
// a facet takes only what it uses.
type Deps struct {
	State rk.State
	Log   *slog.Logger
	// Nodes is the hub's view of the nodes Rookery registered, as its
	// watch reports them.
	Nodes NodeStates
	// Caller says who a call acts for.
	Caller func(ctx context.Context, call *session.ServerCall) rk.Actor
	// Mesh is the mesh's certificate authority, or nil before it is
	// loaded (or on a server without a mesh).
	Mesh func() *authority.Authority
	// Hub is node rookery at the hub once this server has linked, for calls
	// to hosts' facets; nil otherwise.
	Hub func() *node.Node
	// HubURL is this server's hub address, which a move tells hosts.
	HubURL string
	// EdgeURL is the hub's URL on the edge, which host invites name; ""
	// when the server has no edge yet (rookery.network.edge).
	EdgeURL string
	// EdgeAddress is the edge's address, and EdgeName the hub's name on
	// it; "" without an edge.
	EdgeAddress, EdgeName string
	// HubPin answers the hex pin of the hub's key, which every host
	// checks; nil: the server does not know it.
	HubPin func() (string, error)
	// Plugins are the plugins profiles can use, by id: the built-in ones
	// and those installed from sources. Nil: the built-in ones.
	Plugins func(ctx context.Context) (map[string]*provision.Plugin, error)
	// Runtime evaluates plugins and runs their halves; nil when it is
	// off.
	Runtime PluginRuntime
	// PluginRecords are the installed plugins' records; nil: none can be
	// installed.
	PluginRecords PluginRecords
	// StateDir is where rookery serve keeps files, such as the plugins'
	// folders the runtime runs; "" keeps none.
	StateDir string
	// Release is the program hosts update their rookeryd to, with what
	// Rookery read of each host's; nil offers none.
	Release *release.Release
	// ReleaseSource is where newer releases of the program come from.
	ReleaseSource release.Source
	// Upgrade is how an upgrade of the server is asked for and followed;
	// nil: this server cannot upgrade itself.
	Upgrade *upgrade.Channel
	// Restore is the upgrade unit for a restore, in place of Upgrade
	// (tests); nil uses Upgrade.
	Restore Restorer
	// IdentityStack says the server still keeps the identity stack of an
	// earlier release, which Rookery no longer upgrades or backs up.
	IdentityStack bool
	// IdentityMove moves the people of an earlier release's identity stack
	// into the built-in issuer; nil when this server keeps no such stack.
	IdentityMove IdentityMover
	// MigrationResult answers what the move's job gives, from the invites
	// the move kept: a restart cuts the job short, and the server that
	// comes back, which serves the built-in issuer, finishes it. nil keeps
	// none.
	MigrationResult func() (rk.Values, error)
	// Backup says where the files of a backup are; nil: the server cannot
	// make one.
	Backup *Backup
	// Problems are the last warnings and errors rookery serve logged; nil
	// keeps none.
	Problems *logring.Ring
	// ReleaseCheckEvery is how often the server reads it (tests).
	ReleaseCheckEvery time.Duration
	// Identity manages the accounts of the built-in issuer
	// (rookery.accounts); nil under another provider, and the facet
	// answers unavailable.
	Identity rk.IdentityProvider
	// Web keeps the web builds the hub serves (rookery.web); nil: none.
	Web *webbuild.Store
	// WebDir is the folder server.json's hub.webDir names, which the hub
	// serves instead of the builds in Web; "" when it is not set.
	WebDir string
	// WebClient fetches web sources (tests); nil: a client of its own.
	WebClient *http.Client
	// WebFollow is how the last follow of the web source went after an
	// upgrade; nil keeps none in memory.
	WebFollow *WebFollow
	// AgentsEvery is how often the server checks linked hosts (tests).
	AgentsEvery time.Duration
	// MeshMove answers how the hosts are moving off the mesh an earlier
	// release set up; nil, or a nil answer, when the server has no mesh.
	MeshMove func() *MeshMove
	// RelayStatusFile is where the server's link to its relay writes its
	// status; "" when no relay carries the edge.
	RelayStatusFile string
}

// MeshMove is how the hosts are moving off the mesh.
type MeshMove struct {
	// Moved are the hosts linked over the edge, by name.
	Moved []string
	// Waiting are the hosts that haven't moved yet, and why.
	Waiting []HostWaiting
	// Blocked says why no host can move, such as a server without an
	// edge address; "" when they can.
	Blocked string
}

// Why a host hasn't moved off the mesh yet.
const (
	WaitingOffline = "offline"
	WaitingBehind  = "behind"
	WaitingLinking = "linking"
)

// HostWaiting is a host that hasn't moved off the mesh yet.
type HostWaiting struct {
	Host, Reason string
}

// NotMoved are the names of the hosts that haven't moved: every host
// while the move is blocked.
func (m *MeshMove) NotMoved() []string {
	if m == nil {
		return nil
	}
	out := []string{}
	for _, w := range m.Waiting {
		out = append(out, w.Host)
	}
	return out
}

// IdentityMover imports the people of the identity stack of an earlier
// release into the built-in issuer, and answers each one's invite as a
// job's result. *migrateidentity.Mover is one.
type IdentityMover interface {
	Migrate(ctx context.Context, by string, log func(level, text string)) (rk.Values, error)
}

// Restorer is the upgrade unit's channel, as far as a restore uses it:
// asking for a restore, following it, and withdrawing a request the unit
// did not take. *upgrade.Channel is one.
type Restorer interface {
	Installed() bool
	Ask(upgrade.Request) error
	State() (*upgrade.State, error)
	Lines(from int64) ([]upgrade.Line, int64, error)
	Withdraw()
}

// WebFollow is the last time the server took its web build from its web
// source after an upgrade, kept in memory for rookery.server's status.
type WebFollow struct {
	mu   sync.Mutex
	last *WebFollowResult
}

// WebFollowResult is how one follow of the web source went.
type WebFollowResult struct {
	Digest string
	By     string
	At     time.Time
	Err    string
}

// Set records a follow.
func (w *WebFollow) Set(r WebFollowResult) {
	w.mu.Lock()
	w.last = &r
	w.mu.Unlock()
}

// Last is the last follow, or nil when none ran in this process.
func (w *WebFollow) Last() *WebFollowResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last == nil {
		return nil
	}
	r := *w.last
	return &r
}

// Backup is where the files of a backup of the server are, besides the
// state's database: Server.backup puts them in its archive. The key to
// seal values, the bootstrap credential, server.json and the hub's key are
// needed; the mesh's CA certificates are kept when the rookery account can
// read them. The built-in issuer's accounts are in the state.
type Backup struct {
	ServerFile    string
	SecretKeyFile string
	BootstrapFile string
	HubKeyFile    string
	// MeshCerts are the mesh's CA certificates.
	MeshCerts []string
	// OfflineCAKey is the single-machine offline CA's key; "" when this
	// install keeps none.
	OfflineCAKey string
	// RelayFile is the server's pairing with its relay.
	RelayFile string
	// BackupsDir is the server's backups folder, where it keeps the
	// archives a restore, a download or an upload names.
	BackupsDir string
	// LegacyIdentity says an earlier release's identity stack still runs,
	// whose database a backup does not take.
	LegacyIdentity bool
}

// BackupFor is where an installed server with this server.json (read from
// serverFile) has its files.
func BackupFor(c *config.Server, serverFile string) *Backup {
	b := &Backup{ServerFile: serverFile, SecretKeyFile: c.SecretKeyFile, BootstrapFile: c.Hub.Bootstrap.CredentialFile,
		HubKeyFile: filepath.Join(config.HubDir(c.DataDir), config.HubKeyFile), MeshCerts: []string{config.MeshOnlineCert, config.MeshOfflineCert},
		OfflineCAKey: install.OfflineCAKeyPath(c.DataDir), RelayFile: config.RelayFile, BackupsDir: filepath.Join(c.DataDir, "backups"), LegacyIdentity: c.LegacyIdentity()}
	return b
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

// HubNode is node rookery at the hub, or an unavailable error until this
// server has linked to it.
func (d Deps) HubNode() (*node.Node, error) {
	if d.Hub != nil {
		if n := d.Hub(); n != nil {
			return n, nil
		}
	}
	return nil, rk.Fail(14, "rookery.hub_unlinked", "this server is not linked to the hub yet; try again")
}

// NodeStates reports nodes' states at the hub.
type NodeStates interface {
	// Node returns a node's state ("connected", "offline", "disabled")
	// and when it was last connected; ok is false for a node the hub has
	// not reported.
	Node(id string) (state string, lastSeen time.Time, ok bool)
	// Quarantined returns the facets the hub currently quarantines for id.
	Quarantined(id string) []hubctl.QuarantinedFacet
}

// Module is one facet.
type Module struct {
	// Name is the facet's name, such as rookery.hosts.
	Name string
	// Build makes the facet, once; the hub link and the local socket
	// publish the same one; nil for none, such as without what it needs.
	// It must not start anything.
	Build func(d Deps) (*node.Facet, error)
	// Jobs are the job kinds the facet's work runs as; nil: none.
	Jobs func(d Deps) []Job
}

// Job is a job kind and its handler.
type Job struct {
	Kind    string
	Handler rk.JobHandler
	Options rk.HandlerOptions
}

// HostResource is a host's resource for grants: host://<32 hex digits>.
func HostResource(id [16]byte) string { return "host://" + hex.EncodeToString(id[:]) }

// HostLevel is a caller's level on a host: manage on the local socket,
// what the caller's groups give on host facets (hubctl.RoleLevel), else
// the grants on host://<hex>, and at least view for whoever reaches the
// facet that asks.
func (d Deps) HostLevel(ctx context.Context, id [16]byte, c rk.Actor) rk.Level {
	if c.Local {
		return rk.LevelManage
	}
	l := hubctl.RoleLevel(c.Groups, "host."+hex.EncodeToString(id[:]))
	if g, err := d.AccessLevel(ctx, c, HostResource(id)); err == nil && g > l {
		l = g
	}
	return max(l, rk.LevelView)
}

// PluginRecords keep the one record Rookery holds of each installed
// plugin (pluginmanager.Store): where it came from, and the manifest
// and definition it was accepted with. A built-in plugin has a record
// only while it is turned off.
type PluginRecords interface {
	List(ctx context.Context) ([]PluginRecord, error)
	// Get finds a record; rk.ErrNotFound when there is none.
	Get(ctx context.Context, id string) (PluginRecord, error)
	Put(ctx context.Context, r PluginRecord) error
	Delete(ctx context.Context, id string) error
}

// PluginRecord is an installed plugin's record.
type PluginRecord struct {
	ID string
	// Source is the source's id in hex, and Commit its commit.
	Source, Commit, Version string
	// Manifest is plugin.json and Definition the encoded definition.
	Manifest, Definition []byte
	// Dir is the folder its halves run from, or "".
	Dir         string
	Enabled     bool
	Problem     string
	InstalledAt time.Time
	UpdatedAt   time.Time
}

// PluginRuntime evaluates plugins and runs their server and client
// halves: the extension host and its plugin manager. It is nil when the
// plugin runtime could not start.
type PluginRuntime interface {
	// Evaluate reads the plugin in dir: its metadata, its definition,
	// its warnings and its migration steps.
	Evaluate(ctx context.Context, dir string) (*plugindef.Evaluation, error)
	// Migrate applies the migration steps of the plugin in dir to a
	// feature's config, written for version from.
	Migrate(ctx context.Context, dir string, m *plugindef.Manifest, feature, from string, config map[string]any) (map[string]any, error)
	// Install installs or updates a plugin as it was reviewed, writes
	// its record and starts it.
	Install(ctx context.Context, in PluginInstall) error
	Uninstall(ctx context.Context, id string) error
	SetEnabled(ctx context.Context, id string, on bool) error
	// ServerRuntime reports whether plugins' server halves can run. When
	// it is false, plugins with a server half are refused and their
	// records stay inactive.
	ServerRuntime() bool
	// State is a plugin's state in the runtime; ok is false for one it
	// does not hold.
	State(ctx context.Context, id string) (st RuntimePlugin, ok bool, err error)
}

// ServerRuntimeOffReason is why a plugin with a server half is refused while
// the server-side plugin runtime is off.
const ServerRuntimeOffReason = "plugins.server_runtime_off"

// ServerRuntimeOffMessage says why the plugin id's server half does not run.
func ServerRuntimeOffMessage(id string) string {
	return id + " has a server half, and the server-side plugin runtime is off on this server (server.json plugins.serverRuntime)"
}

// PluginInstall is a plugin to install as reviewed: its folder, its
// source (in hex) and commit, its manifest and its definition.
type PluginInstall struct {
	Dir, Source, Commit string
	Manifest            *plugindef.Manifest
	Definition          *plugindef.Definition
}

// RuntimePlugin is a plugin as the runtime runs it.
type RuntimePlugin struct {
	Enabled bool
	Active  bool
	Problem string
	Facets  []string
	// Restarts is how often its server half ended by itself within the
	// restart window.
	Restarts int
}
