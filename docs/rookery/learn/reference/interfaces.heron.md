# Interfaces {#interfaces}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The reference of every interface, generated from the definitions. See ../README.md for how they are made and changed.

| Interface | Version | Implemented by | Covers |
|---|---|---|---|
| rookery.host@1 | 1.12.0 | host.&lt;id>, published by rookeryd on every managed host | The host controller: status, updates and power, sessions as byte streams, files, units, logs, processes, applying a bundle, the host's mesh configuration, port forwards, endpoint dialing, and Compose projects and volumes on its Docker engine. Methods at use act as the agent account; methods at manage act as root or change the host. Sessions of the agent account are shared; those of other accounts are their opener's. Lasting terminals run programs and coding agents that outlive rookeryd. |
| rookery.provisioner@1 | 1.0.0 | host.&lt;id>.prov.&lt;plugin>.&lt;type>, published by a node's rookeryd for each provisioner type its features offer | An engine adapter on the nest's own engine: describe, check, destroy, power, status, list, logs, exec and first contact through the engine. Each kind it makes is a method the facet adds, createMachine, whose input struct holds the kind's arguments as a struct of the facet's own. Work that takes time streams its progress; Rookery runs it inside its own jobs. |
| rookery.feature@1 | 1.0.0 | host.&lt;id>.f2.&lt;plugin>.&lt;feature>, published by rookeryd for each feature its last apply applied | An applied plugin feature: its state (the config it was applied with, its units, the plugin's version, the apply). The facet's other methods are the feature's actions, from the plugin's definition: each takes a struct and streams lines, or bytes for a terminal. |
| rookery.hosts@1 | 1.5.0 | rookery.hosts on node rookery | The hosts Rookery keeps, by id: listing, watching, renaming, enrolling with an invite, removing, applying and roll-outs. |
| rookery.profiles@1 | 1.2.0 | rookery.profiles on node rookery | Hosts' profiles, with revisions: what an apply makes of a host. And the catalogue of host types, role settings and plugin features a profile can hold. |
| rookery.provisioners@1 | 1.0.0 | rookery.provisioners on node rookery | The provisioner facets at the hub, with the caller's level on each and a check of its engine. Rookery stores no provisioners. |
| rookery.machines@1 | 1.0.0 | rookery.machines on node rookery | The machines provisioners made, each with the provisioner facet that holds it: create, destroy and power as jobs, refresh, exec, logs, and byte streams to their endpoints. |
| rookery.services@1 | 1.0.0 | rookery.services on node rookery | Docker services on hosts that have docker/engine applied: structured specs with revisions, deploys and rollbacks as jobs, start, stop, status, logs and a shell in a container, and the volumes on those hosts. |
| rookery.plugins@2 | 2.1.0 | rookery.plugins on node rookery | Plugin sources pinned by commit, which follow a ref or published releases, reviewing plugins evaluated in the sandbox, installing and upgrading them as reviewed, and the installed plugins with their stored definitions. |
| rookery.access@1 | 1.0.0 | rookery.access on node rookery | Grants of view, use and manage on resources and records, with inheritance, and the caller's own levels. |
| rookery.vcs@1 | 1.1.0 | a provider's facet, such as host.&lt;id>.vcs, published by rookeryd for the git checkouts on a host, or by a plugin | A version control provider: a repository's branches, tags, revisions, diffs, trees and files, and, as the provider's abilities allow, its working copy, staging, commits, pushes, branches, merges, rewriting, stacks, locks, sparse workspaces and linked working copies. Revisions and branches are opaque ids. |
| rookery.secrets@1 | 1.0.0 | rookery.secrets on node rookery | Secrets sealed at rest, globally for a namespace or for one person. |
| rookery.accounts@1 | 1.0.0 | rookery.accounts on node rookery, on a server whose identity provider Rookery installed | The accounts at the identity provider Rookery installed: list, invite, deactivate, reactivate, remove and start a password reset, for administrators. |
| rookery.jobs@1 | 1.0.0 | rookery.jobs on node rookery | Jobs and how to follow them, and leases with fences. |
| rookery.audit@1 | 1.0.0 | rookery.audit on node rookery | The record of what was done, by whom, to what. |
| rookery.release@1 | 1.0.0 | rookery.release on node rookery | The rookery program the server runs, for each system it holds, which hosts fetch to update their rookeryd, and whether they do so as they link. |
| rookery.server@1 | 1.3.0 | rookery.server on node rookery | The server itself: the version of the rookery program it runs, the newest release its release source offers, whether it upgrades itself, and upgrading it. |
| rookery.web@1 | 1.0.0 | rookery.web on node rookery | The web build the hub serves in a browser: a source it is fetched from, which an admin checks and accepts, or an upload, kept in versions and switched atomically. |
| rookery.console@1 | 1.1.0 | rookery.console on node rookery | A sketch: views composed from several facets for the console's pages, one call each. |
| rookery.local@1 | 1.1.0 | rookery.local on rookery serve's local socket | This rookery serve's own state, on the local socket only, for the CLI on the same machine. |
