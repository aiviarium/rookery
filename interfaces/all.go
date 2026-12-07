package interfaces

import "github.com/aiviarium/sparrow/go/schema"

// The interfaces, in the order of the reference.
var (
	// Host is the host controller.
	Host = define("rookery.host", "1.21.0", "host.<id>, published by rookeryd on every managed host",
		"The host controller: status, updates and power, sessions as byte streams, files, units, logs, processes, applying a bundle, the host's mesh configuration, browser URLs a program asks to open, port forwards, endpoint dialing, and Compose projects and volumes on its Docker engine. Methods at use act as the agent account; methods at manage act as root or change the host. Sessions of the agent account are shared; those of other accounts are their opener's. Lasting terminals run programs and coding agents that outlive rookeryd.").
		retire(schema.SpaceType, 430, 445).retire(schema.SpaceMethod, 420, 427)
	// Provisioner is an engine adapter that makes things.
	Provisioner = define("rookery.provisioner", "1.1.0", "host.<id>.prov.<plugin>.<type>, published by a node's rookeryd for each provisioner type its features offer",
		"An engine adapter on the nest's own engine: describe, check, destroy, power, status, list, logs, exec and first contact through the engine. Each kind it makes is a method the facet adds, createMachine, whose input struct holds the kind's arguments as a struct of the facet's own. Work that takes time streams its progress; Rookery runs it inside its own jobs.")
	// Feature is an applied plugin feature on a host.
	Feature = define("rookery.feature", "1.1.0", "host.<id>.f2.<plugin>.<feature>, published by rookeryd for each feature its last apply applied",
		"An applied plugin feature: its state (the config it was applied with, its units, the plugin's version, the apply, its actions' availability and the last account result). The facet's other methods are the feature's actions, from the plugin's definition: each takes a struct and streams lines, or bytes for a terminal.")
	// Hosts is the hosts Rookery keeps.
	Hosts = define("rookery.hosts", "1.7.0", "rookery.hosts on node rookery",
		"The hosts Rookery keeps, by id: listing, watching, renaming, enrolling with an invite, removing, applying, roll-outs and their features' actions as jobs.")
	// Profiles is hosts' profiles.
	Profiles = define("rookery.profiles", "1.4.0", "rookery.profiles on node rookery",
		"Hosts' profiles, with revisions: what an apply makes of a host. And the catalogue of host types, role settings and plugin features a profile can hold.")
	// Provisioners is the provisioner facets at the hub.
	Provisioners = define("rookery.provisioners", "1.0.0", "rookery.provisioners on node rookery",
		"The provisioner facets at the hub, with the caller's level on each and a check of its engine. Rookery stores no provisioners.")
	// Machines is what provisioners made.
	Machines = define("rookery.machines", "1.1.0", "rookery.machines on node rookery",
		"The machines provisioners made, each with the provisioner facet that holds it: create, destroy and power as jobs, refresh, exec, logs, and byte streams to their endpoints.")
	// Services is Docker services on hosts.
	Services = define("rookery.services", "1.1.0", "rookery.services on node rookery",
		"Docker services on hosts that have docker/engine applied: structured specs with revisions, deploys and rollbacks as jobs, start, stop, status, logs and a shell in a container, and the volumes on those hosts.")
	// Mesh is the mesh's certificate authority.
	Mesh = define("rookery.mesh", "1.2.0", "rookery.mesh on node rookery",
		"Rookery as the Nebula mesh's certificate authority: invites, joining, renewal, the CAs, issued certificates and revocation.")
	// Plugins is plugin sources and installed plugins.
	Plugins = define("rookery.plugins", "2.8.0", "rookery.plugins on node rookery",
		"Plugin sources pinned by commit, which follow a ref or published releases or take a folder's content from a client's upload, reviewing plugins evaluated in the sandbox, installing and upgrading them as reviewed, and the installed plugins with their stored definitions.").
		retire(schema.SpaceType, 141, 143).retire(schema.SpaceType, 579, 586).
		retire(schema.SpaceService, 2, 2).retire(schema.SpaceMethod, 20, 21)
	// Access is grants on resources.
	Access = define("rookery.access", "1.0.0", "rookery.access on node rookery",
		"Grants of view, use and manage on resources and records, with inheritance, and the caller's own levels.")
	// Vcs is a version control provider.
	Vcs = define("rookery.vcs", "1.4.0", "a provider's facet, such as host.<id>.vcs, published by rookeryd for the git checkouts on a host, or by a plugin",
		"A version control provider: a repository's branches, tags, revisions, diffs, trees and files, and, as the provider's abilities allow, its working copy, staging, commits, pushes, branches, merges, rewriting, stacks, locks, sparse workspaces and linked working copies. Revisions and branches are opaque ids.")
	// Forges is a host's code hosts.
	Forges = define("rookery.forges", "1.0.0", "host.<id>.forges, published by rookeryd for the code hosts the host's agent account is signed in to",
		"Code hosts the agent account is signed in to through their official CLIs: the accounts, their owners, their repositories and cloning one into the agent's file roots with progress. Credentials stay with each CLI.")
	// Catalogue is the curated package catalogue.
	Catalogue = define("rookery.catalogue", "1.0.0", "rookery.catalogue on node rookery",
		"The curated package catalogue: entries in groups such as office, graphics, OCR, build tools, CLI tools, fonts, Python and Node, filtered and paged, and a search across the catalogue and a host's package managers.")
	// Packages are the packages a host's package managers know.
	Packages = define("rookery.packages", "1.0.0", "host.<id>.packages, published by rookeryd for the packages its package managers can search",
		"Packages from a host's sources: apt through apt-cache, npm through its registry, and pipx through PyPI, with descriptions, approximate installed sizes and what is installed.")
	// Secrets is sealed secrets.
	Secrets = define("rookery.secrets", "1.0.0", "rookery.secrets on node rookery",
		"Secrets sealed at rest, globally for a namespace or for one person.")
	// Accounts is the embedded issuer's accounts.
	Accounts = define("rookery.accounts", "1.2.0", "rookery.accounts on node rookery",
		"The accounts at the issuer the server serves: list, invite, deactivate, reactivate, remove, reset a sign-in, change a role and end a pause, for administrators, and each signed-in person's own credentials. A server that trusts another issuer answers every method with unavailable.")
	// Jobs is jobs and leases.
	Jobs = define("rookery.jobs", "1.2.0", "rookery.jobs on node rookery",
		"Jobs and how to follow them, with their steps, and leases with fences.")
	// Audit is the audit record.
	Audit = define("rookery.audit", "1.1.0", "rookery.audit on node rookery",
		"The record of what was done, by whom, to what.")
	// Release is the server's rookery program.
	Release = define("rookery.release", "1.0.0", "rookery.release on node rookery",
		"The rookery program the server runs, for each system it holds, which hosts fetch to update their rookeryd, and whether they do so as they link.")
	// Server is the server itself: its version and what is newer.
	Server = define("rookery.server", "1.9.0", "rookery.server on node rookery",
		"The server itself: the version of the rookery program it runs, the newest release its release source offers, whether it upgrades itself, upgrading it, its backups, moving its hosts to a new address, and moving its people off the identity stack of an earlier release.")
	// Web is the web build the hub serves.
	Web = define("rookery.web", "1.0.0", "rookery.web on node rookery",
		"The web build the hub serves in a browser: a source it is fetched from, which an admin checks and accepts, or an upload, kept in versions and switched atomically.")
	// Console is views for the console.
	Console = define("rookery.console", "1.1.0", "rookery.console on node rookery",
		"A sketch: views composed from several facets for the console's pages, one call each.")
	// Local is the local socket's own facet.
	Local = define("rookery.local", "1.1.0", "rookery.local on rookery serve's local socket",
		"This rookery serve's own state, on the local socket only, for the CLI on the same machine.")
)

// Platform are the interfaces of the shared facets that rookery serve
// also serves on the extension host's pipe session, for plugins' server
// halves.
func Platform() []*Def { return []*Def{Audit, Jobs, Secrets} }

// PipeViews are the interfaces of node rookery's facets whose read-only
// part the extension host's pipe also serves: rookery.hosts's list, get,
// getByName and watch, for plugins with hosts:view. The SDK offers only
// those methods (sdk/src/api.ts).
func PipeViews() []*Def { return []*Def{Hosts} }

// The extension host's pipe session with rookery serve (rookery/exthost
// and host/): the host serves rookery.ext, Go serves rookery.exthost and
// Rookery's facets. Who a call acts for travels in the call's
// rookery.token metadata, never in its input.
var (
	// Ext is what rookery serve asks of its extension host.
	Ext = defineInternal("rookery.ext", "1.1.0", "the extension host, on its pipe session with rookery serve",
		"Starting and stopping plugins' server halves, and running one attempt of a job.").
		retire(schema.SpaceType, 131, 131).retire(schema.SpaceMethod, 3, 3)
	// ExtHost is what the extension host tells rookery serve.
	ExtHost = defineInternal("rookery.exthost", "1.2.0", "rookery serve, on the extension host's pipe session",
		"Logs, a job's progress, steps and log, a worker that ended, and the job kinds a plugin's server half handles.").
		retire(schema.SpaceType, 132, 132).retire(schema.SpaceMethod, 6, 6)
)

// Plugin is the sandbox that evaluates a plugin's plugin.ts: a Bun worker
// with no network, files, processes or environment, run once per call by
// rookery/pluginmanager (one method per run: its name in argv, the encoded
// input on stdin, the encoded output on stdout).
var Plugin = defineInternal("rookery.plugin", "2.2.0", "the plugin sandbox, one run of bun per call",
	"Evaluating a plugin's definition, and carrying a feature's config values from an earlier version with the plugin's migrate.").
	retire(schema.SpaceType, 579, 586)
