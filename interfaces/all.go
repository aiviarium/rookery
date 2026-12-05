package interfaces

// The interfaces, in the order of the reference.
var (
	// Host is the host controller.
	Host = define("rookery.host", "1.12.0", "host.<id>, published by rookeryd on every managed host",
		"The host controller: status, updates and power, sessions as byte streams, files, units, logs, processes, applying a bundle, the host's mesh configuration, port forwards, endpoint dialing, and Compose projects and volumes on its Docker engine. Methods at use act as the agent account; methods at manage act as root or change the host. Sessions of the agent account are shared; those of other accounts are their opener's. Lasting terminals run programs and coding agents that outlive rookeryd.",
		hostDef)
	// Provisioner is an engine adapter that makes things.
	Provisioner = define("rookery.provisioner", "1.0.0", "host.<id>.prov.<plugin>.<type>, published by a node's rookeryd for each provisioner type its features offer",
		"An engine adapter on the nest's own engine: describe, check, destroy, power, status, list, logs, exec and first contact through the engine. Each kind it makes is a method the facet adds, createMachine, whose input struct holds the kind's arguments as a struct of the facet's own. Work that takes time streams its progress; Rookery runs it inside its own jobs.",
		provisionerDef)
	// Feature is an applied plugin feature on a host.
	Feature = define("rookery.feature", "1.0.0", "host.<id>.f2.<plugin>.<feature>, published by rookeryd for each feature its last apply applied",
		"An applied plugin feature: its state (the config it was applied with, its units, the plugin's version, the apply). The facet's other methods are the feature's actions, from the plugin's definition: each takes a struct and streams lines, or bytes for a terminal.",
		featureDef)
	// Hosts is the hosts Rookery keeps.
	Hosts = define("rookery.hosts", "1.5.0", "rookery.hosts on node rookery",
		"The hosts Rookery keeps, by id: listing, watching, renaming, enrolling with an invite, removing, applying and roll-outs.",
		hostsDef)
	// Profiles is hosts' profiles.
	Profiles = define("rookery.profiles", "1.2.0", "rookery.profiles on node rookery",
		"Hosts' profiles, with revisions: what an apply makes of a host. And the catalogue of host types, role settings and plugin features a profile can hold.",
		profilesDef)
	// Provisioners is the provisioner facets at the hub.
	Provisioners = define("rookery.provisioners", "1.0.0", "rookery.provisioners on node rookery",
		"The provisioner facets at the hub, with the caller's level on each and a check of its engine. Rookery stores no provisioners.",
		provisionersDef)
	// Machines is what provisioners made.
	Machines = define("rookery.machines", "1.0.0", "rookery.machines on node rookery",
		"The machines provisioners made, each with the provisioner facet that holds it: create, destroy and power as jobs, refresh, exec, logs, and byte streams to their endpoints.",
		machinesDef)
	// Services is Docker services on hosts.
	Services = define("rookery.services", "1.0.0", "rookery.services on node rookery",
		"Docker services on hosts that have docker/engine applied: structured specs with revisions, deploys and rollbacks as jobs, start, stop, status, logs and a shell in a container, and the volumes on those hosts.",
		servicesDef)
	// Mesh is the mesh's certificate authority.
	Mesh = define("rookery.mesh", "1.2.0", "rookery.mesh on node rookery",
		"Rookery as the Nebula mesh's certificate authority: invites, joining, renewal, the CAs, issued certificates and revocation.",
		meshDef)
	// Plugins is plugin sources and installed plugins.
	Plugins = define("rookery.plugins", "2.0.0", "rookery.plugins on node rookery",
		"Plugin sources pinned by commit, which follow a ref or published releases, reviewing plugins evaluated in the sandbox, installing and upgrading them as reviewed, and the installed plugins with their stored definitions.",
		pluginsDef)
	// Access is grants on resources.
	Access = define("rookery.access", "1.0.0", "rookery.access on node rookery",
		"Grants of view, use and manage on resources and records, with inheritance, and the caller's own levels.",
		accessDef)
	// Vcs is a version control provider.
	Vcs = define("rookery.vcs", "1.1.0", "a provider's facet, such as host.<id>.vcs, published by rookeryd for the git checkouts on a host, or by a plugin",
		"A version control provider: a repository's branches, tags, revisions, diffs, trees and files, and, as the provider's abilities allow, its working copy, staging, commits, pushes, branches, merges, rewriting, stacks, locks, sparse workspaces and linked working copies. Revisions and branches are opaque ids.",
		vcsDef)
	// Secrets is sealed secrets.
	Secrets = define("rookery.secrets", "1.0.0", "rookery.secrets on node rookery",
		"Secrets sealed at rest, globally for a namespace or for one person.",
		secretsDef)
	// Accounts is the identity provider's accounts.
	Accounts = define("rookery.accounts", "1.0.0", "rookery.accounts on node rookery, on a server whose identity provider Rookery installed",
		"The accounts at the identity provider Rookery installed: list, invite, deactivate, reactivate, remove and start a password reset, for administrators.",
		accountsDef)
	// Jobs is jobs and leases.
	Jobs = define("rookery.jobs", "1.0.0", "rookery.jobs on node rookery",
		"Jobs and how to follow them, and leases with fences.",
		jobsDef)
	// Audit is the audit record.
	Audit = define("rookery.audit", "1.0.0", "rookery.audit on node rookery",
		"The record of what was done, by whom, to what.",
		auditDef)
	// Release is the server's rookery program.
	Release = define("rookery.release", "1.0.0", "rookery.release on node rookery",
		"The rookery program the server runs, for each system it holds, which hosts fetch to update their rookeryd, and whether they do so as they link.",
		releaseDef)
	// Server is the server itself: its version and what is newer.
	Server = define("rookery.server", "1.2.0", "rookery.server on node rookery",
		"The server itself: the version of the rookery program it runs, the newest release its release source offers, whether it upgrades itself, and upgrading it.",
		serverDef)
	// Web is the web build the hub serves.
	Web = define("rookery.web", "1.0.0", "rookery.web on node rookery",
		"The web build the hub serves in a browser: a source it is fetched from, which an admin checks and accepts, or an upload, kept in versions and switched atomically.",
		webDef)
	// Console is views for the console.
	Console = define("rookery.console", "1.1.0", "rookery.console on node rookery",
		"A sketch: views composed from several facets for the console's pages, one call each.",
		consoleDef)
	// Local is the local socket's own facet.
	Local = define("rookery.local", "1.1.0", "rookery.local on rookery serve's local socket",
		"This rookery serve's own state, on the local socket only, for the CLI on the same machine.",
		localDef)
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
