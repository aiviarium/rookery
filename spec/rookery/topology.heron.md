# Nodes, facets and calls {#topology}

Rookery speaks only Sparrow, and the hub bridges it to other protocols. Every capability is a facet on one of two kinds of node, and a
facet's name says where it comes from: the machine's node first, then what is inside it.

| Node        | Its facets                                                                                     |
| ----------- | ---------------------------------------------------------------------------------------------- |
| `rookery`   | One facet per [interface](#topology.interfaces) of the server, each named as its interface, such as `rookery.hosts` and `rookery.issues` |
| `host.<id>` | The host itself, `host.<id>`; one `host.<id>.f2.<plugin>.<feature>` per applied feature; one `host.<id>.svc.<plugin>.<feature>.<name>` per feature service facet; one `host.<id>.prov.<plugin>.<type>` per offered provisioner; `host.<id>.vcs`, `host.<id>.forges` and `host.<id>.packages` |

<term id="host_id" aliases={["host id"]}>
A host's identity: 32 lower-case hexadecimal digits that never change, unlike its name.
</term>

<rule id="one_node_per_machine" refs={[system.server, extensible]}>
<must>open no Sparrow node but `rookery` on the server and `host.<id>` on each host</must>
<then>a facet's name tells a caller which machine serves it</then>
</rule>

<rule id="facet_named_by_interface" refs="system.server">
<must>name every facet of the node `rookery` as the interface it implements, `rookery.<name>`, and publish one facet per interface</must>
</rule>

<rule id="identity_from_call" refs={[system.server, api_first]}>
<must>take the caller's identity from the call's context, never from a parameter</must>
</rule>

<rule id="no_assumed_client" refs={[system.server, api_first]}>
<must_not>answer a call with a prompt, a redirect or an instruction to open a link</must_not>
<then>a script, an agent and a renderer get the same answers</then>
</rule>

<rule id="long_work_is_a_job" refs="system.server">
<must>answer a call that starts long work with a job id at once, and report the work's progress, log and result through `rookery.jobs.watch`</must>
</rule>

<rule id="status_errors" refs={[system.server, api_first]}>
<must>report every failure as a Sparrow status code with an error detail that says what to do next</must>
</rule>

<term id="error_detail" aliases={["error detail"]}>
The typed detail of a Rookery error or failure: a stable dotted reason such as
`machine.join_failed`, a message for people, whether trying again unchanged may succeed, and
what to do next when there is something.
</term>

<rule id="detail_on_every_error" refs="system.server">
<must>give an error that has no more specific detail an [error detail](#topology.error_detail), with the core status's name as its reason when nothing more specific is known</must>
<then>a client can show every error by its reason without parsing its text</then>
</rule>

<rule id="detail_in_failures" refs="system.server">
<must>carry an error detail in every failure a job or a record reports, such as a job's failure and a machine's problem</must>
</rule>

<rule id="clean_messages" refs="system.server">
<must_not>put Sparrow's protocol prefixes, stack traces or secrets into an error's message or its error detail</must_not>
</rule>

<rule id="clean_cli_messages" refs="system.command_line">
<must_not>print Sparrow's protocol prefixes, such as `sparrow: failed_precondition:`, in the errors it shows, also those of the servers it called</must_not>
</rule>

<rule id="daemon_error_detail" refs="system.host_daemon">
<must>give its own errors an error detail as the server does, with no protocol prefix, stack trace or secret in it</must>
</rule>

<rule id="raw_detail_in_logs" refs="system.server">
<must>write the raw output of a failed command or engine call to the log of the job that ran it</must>
</rule>

<rule id="control_path" refs={[system.server, survives_failures]}>
<must>carry control, applying, provisioning, profiles and roll-outs, from a client through the hub to the server, which calls the host as `node:rookery` with the caller's context, so the hub checks both</must>
</rule>

<rule id="data_path" refs={[system.hub, survives_failures]}>
<must>carry data paths, terminals, files, logs, port forwards and feature actions, from a client through the hub to the host directly, never through the server</must>
<then>a restart of the server drops none of them; the server decides who may use them through the grants it writes</then>
</rule>

<rule id="contract_conformance" refs={[system.server, extensible]}>
<must>publish every facet with the interface document it implements, and declare no method it has no handler for</must>
</rule>

## The system's shape {#shape}

Rookery is one program and one server process on one database. It comes in two installs,
which differ in their hub, their backend and who signs in, and in nothing else.

| Install        | Hub                                                        | Backend  | People                                   |
| -------------- | ---------------------------------------------------------- | -------- | ---------------------------------------- |
| Server         | A `sparrow hub` unit on the edge, configured by the install | Postgres | Signed in at the embedded issuer          |
| Single machine | The local hub `sparrow hub` runs with no configuration     | SQLite   | The local hub's administrator, by its key |

<term id="server_install" aliases={["server install"]}>
A server set up with `rookery server install`, on systemd or as a Docker project, for many
people and hosts.
</term>

<term id="single_machine" aliases={["single-machine install", "single machine"]}>
`rookery serve` run by a person on their own machine with no server configuration, on the
hub `sparrow hub` runs there with none.
</term>

<rule id="one_program" refs="system.command_line">
<must>be one program, `rookery`, that is the command line, the server (`rookery serve`), the host daemon, the terminal holder, the relay and the upgrader</must>
</rule>

<rule id="one_server_process" refs="system.server">
<must>run as one process that serves every facet of the node `rookery`, the embedded issuer and the local socket, and runs the jobs and the primitives' upkeep, with no other process or runtime of Rookery's beside it on the server but the hub and the upgrader</must>
</rule>

<rule id="one_backend" refs="system.server">
<must>keep every record it has in the one [backend](#system.backend) through the storage interfaces of the [primitives](#storage) and of Sparrow's [sign-in](#sparrow.sign_in.storage), and blob bytes in the one [blob store](#system.blob_store)</must>
<then>one backup, one restore and one migration path cover the whole server</then>
</rule>

<rule id="own_records_as_rows" refs="system.server">
<must>keep its own records, hosts, hub links, profiles, machines, services and plugins, as rows of collections it declares in its namespace `rookery`, values of its stored values, grants, jobs, audit entries and secrets, as any app keeps its data</must>
<then>no part of Rookery has a table, a query or a migration of its own outside the backends</then>
</rule>

<rule id="backend_by_install" refs="system.command_line">
<must>use Postgres for a [server install](#topology.shape.server_install) and SQLite for a [single-machine install](#topology.shape.single_machine), record which in the server's configuration, and offer no other choice</must>
</rule>

<rule id="managed_postgres" refs="system.command_line">
<must>on a server install with systemd, install Ubuntu's `postgresql` package and make the role and database `rookery`, which `rookery serve` reaches over the database's Unix socket with peer authentication; as a Docker project, run a `postgres` service of the official image's current major release, with its password in a file of the volume `etc`; and with `--database URL`, use the operator's database instead, its password read from standard input</must>
<then>a systemd server's database has no password to keep</then>
</rule>

<rule id="single_machine_paths" refs="system.server">
<while>it runs as a [single-machine install](#topology.shape.single_machine)</while>
<must>keep its state in `$XDG_STATE_HOME/rookery`, else `~/.local/state/rookery`, made with mode 0700: the SQLite database `rookery.db`, blobs in `blobs/` and the sealing key in `seal.key`, mode 0600</must>
</rule>

<rule id="single_machine_hub" refs="system.server">
<while>it runs as a [single-machine install](#topology.shape.single_machine)</while>
<must>find the hub by the descriptor `running.json` of Sparrow's local hub, take it over with the local administrator's key the descriptor names, as a server takes its hub over ([ownership](#hub.ownership)), and fail with `no hub: start one with "sparrow hub"` when there is no descriptor</must>
</rule>

<rule id="single_machine_people" refs="system.server">
<while>it runs as a [single-machine install](#topology.shape.single_machine)</while>
<must>count the local hub's administrator, `key:<fingerprint>`, as Rookery's one administrator, run no issuer and publish no `rookery.accounts`</must>
<then>a single machine needs no sign-in beyond the key Sparrow made for its person</then>
</rule>

<rule id="single_machine_hosts" refs="system.server">
<while>it runs as a [single-machine install](#topology.shape.single_machine)</while>
<must>take one host, the machine itself, with an invite that names the local hub's address and pin and comes without a join script or cloud-init, which install Rookery on another machine, and refuse an invite for a second host and a host added over SSH, saying that more hosts need a server install</must>
<rationale>the local hub listens on loopback alone, so only a host daemon on the same machine reaches it</rationale>
</rule>

<rule id="local_hub_client" refs="system.command_line">
<must>reach, with no `--hub` given and no sign-in kept, the local hub that Sparrow's descriptor names, with its pin and its administrator's key, as the `sparrow` program's client commands do</must>
</rule>

<rule id="server_units" refs="system.command_line">
<must>on a server install with systemd, run the hub as the unit `rookery-hub`, the `sparrow` program of the Sparrow release Rookery is built with, from the static configuration the install writes, and `rookery serve` as the unit `rookery` under the account `rookery`</must>
</rule>

## Interfaces {#interfaces}

Every interface is Rookery's, named `rookery.<name>`, and each concern has one. The facets of
the node `rookery` implement the first group; the local socket's facet the second; the host
daemon's facets, and a plugin's for `rookery.vcs`, the third.

| Interface               | What it is                                                                        |
| ----------------------- | --------------------------------------------------------------------------------- |
| `rookery.hosts`         | The hosts by id: listing, watching, renaming, enrolling, removing, applying, roll-outs and features' actions as jobs |
| `rookery.profiles`      | Hosts' profiles with revisions, and the catalogue of host types, roles and features |
| `rookery.provisioners`  | The provisioner facets at the hub, with the caller's level and a check of each    |
| `rookery.machines`      | The machines provisioners made: create, destroy and power as jobs, exec, logs and endpoint streams |
| `rookery.services`      | Docker services on hosts: specs with revisions, deploys, rollbacks and volumes    |
| `rookery.plugins`       | Plugin sources, reviews, installs and the installed plugins                       |
| `rookery.catalogue`     | The curated package catalogue and a search across it and a host's package managers |
| `rookery.release`       | The rookery program hosts update their daemon to                                  |
| `rookery.server`        | The server: its version, releases, upgrades, backups, restores, moves and edge    |
| `rookery.accounts`      | The embedded issuer's accounts, and each person's own credentials                 |
| `rookery.access`        | Grants of view, use and manage on resources, with inheritance                     |
| `rookery.jobs`          | Jobs with steps and logs, followed with `watch`, and leases with fences           |
| `rookery.audit`         | The record of what was done, by whom, to what                                     |
| `rookery.secrets`       | Secrets sealed at rest, for a namespace or a person                               |
| `rookery.apps`          | What apps declare: collections, kinds of space and settings                       |
| `rookery.data`          | Rows of collections: filters, aggregates, history, batches, live queries and the change feed |
| `rookery.entities`      | Entities by URI: resolved, searched and referenced across apps                    |
| `rookery.blobs`         | Files by id and hash, as byte streams                                             |
| `rookery.events`        | Events delivered at most once to whoever listens now                              |
| `rookery.settings`      | Declared settings, resolved through layered scopes                                |
| `rookery.storage`       | Values by key with revisions, for a namespace's own state                         |
| `rookery.users`         | The people who sign in, and the groups grants name                                |
| `rookery.spaces`        | Spaces: personal, team and project spaces, and the kinds apps declare             |
| `rookery.notify`        | Each person's inbox of notifications, answers and preferences                     |
| `rookery.documents`     | Markdown documents and pages, with versions                                       |
| `rookery.issues`        | Issues of keyed spaces: workflow states, cycles, relations, comments and history  |
| `rookery.messages`      | Channels and conversations: threads, reactions, mentions, read state and retention |
| `rookery.sources`       | Repositories, change requests, statuses, actions and timelines                    |
| `rookery.directory`     | `sparrow.directory`: people's names, pictures and groups for any client           |
| `rookery.local`         | This `rookery serve`'s own state, on the local socket only                        |
| `rookery.host`          | The host controller                                                               |
| `rookery.feature`       | An applied plugin feature: its state, and its actions as methods                  |
| `rookery.provisioner`   | An engine adapter on a nest                                                       |
| `rookery.vcs`           | A version control provider                                                        |
| `rookery.forges`        | The code hosts a host's agent account is signed in to                             |
| `rookery.packages`      | The packages a host's package managers know                                       |

<rule id="one_interface_each" refs="system.server">
<must>implement each interface the [table](#topology.interfaces) lists, and no other interface of its own</must>
<then>no interface exists for a client's pages, a web build, a web module or a client's preferences</then>
</rule>

<rule id="written_once" refs="system.server">
<must>define each interface once, as a Heron service in `rookery/interfaces/heron/<name>/`, which `std/sparrow` makes a facet with nothing written for it, with a `sparrow.facet` block only where it sets flags, names or [authored views](#clients.views), and publish the interface document that `sparrow generate sparrow` writes from it</must>
<then>no schema is built in code and no second interface format exists</then>
</rule>

<rule id="documents_current" refs="system.server">
<must>fail its checks while an interface document differs from what `sparrow generate sparrow` writes from the interface's tree</must>
</rule>

<rule id="service_interfaces" refs="system.host_daemon">
<must>implement `rookery.host`, `rookery.feature`, `rookery.provisioner`, `rookery.vcs`, `rookery.forges` and `rookery.packages` as service interfaces of their trees (Sparrow's language, `std/sparrow` 3.0), whose ids the trees' `sparrow.lock` holds once a release has them</must>
</rule>
