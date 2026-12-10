// Package facet is what Rookery's facets of node rookery share. Each
// facet lives in a package of its own that exports a Module; the list
// rookery serve publishes is serve.Modules.
package facet

import (
	"context"
	"encoding/hex"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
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
	// Runtime evaluates and installs plugins; nil when it is off.
	Runtime PluginManager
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
	// Docker says the server is a Docker install, whose nests make machines
	// with the Docker engine rather than Incus.
	Docker bool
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
	// PluginSources is the folder uploaded plugin sources live in; "" keeps
	// none.
	PluginSources string
	// AgentsEvery is how often the server checks linked hosts (tests).
	AgentsEvery time.Duration
	// RelayStatusFile is where the server's link to its relay writes its
	// status; "" when no relay carries the edge.
	RelayStatusFile string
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

// Backup is where the files of a backup of the server are, besides the
// state's database: Server.backup puts them in its archive. The key to
// seal values, the bootstrap credential, server.json and the hub's key are
// needed. The built-in issuer's accounts are in the state.
type Backup struct {
	ServerFile    string
	SecretKeyFile string
	BootstrapFile string
	HubKeyFile    string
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
		HubKeyFile: filepath.Join(config.HubDir(c.DataDir), config.HubKeyFile),
		RelayFile:  config.RelayFile, BackupsDir: filepath.Join(c.DataDir, "backups"), LegacyIdentity: c.LegacyIdentity()}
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
	// Dir is the folder it was installed from, or "".
	Dir         string
	Enabled     bool
	Problem     string
	InstalledAt time.Time
	UpdatedAt   time.Time
}

// PluginManager evaluates and migrates plugins in this process, and
// installs them: their records. It is nil when rookery serve leaves
// plugins off.
type PluginManager interface {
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
}

// PluginInstall is a plugin to install as reviewed: its folder, its
// source (in hex) and commit, its manifest and its definition.
type PluginInstall struct {
	Dir, Source, Commit string
	Manifest            *plugindef.Manifest
	Definition          *plugindef.Definition
}
