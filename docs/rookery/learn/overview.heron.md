# Introduction {#overview}

Rookery manages Ubuntu machines for coding agents. Each machine is a *host*: it runs `rookeryd`, which dials in to a Sparrow hub over a link of its own. Through the hub you open terminals on a host, move files and read its logs. You run its actions and apply its profile the same way, without SSH once the host is enrolled.

A Rookery server is one Ubuntu machine. `rookery server install` puts everything on it: the hub, `rookery serve` with its own sign-in, Postgres, and the edge every machine links to. The same `rookery` program is the command line you use from your own machine, the daemon on every host and the installer. On your own machine, `rookery serve` runs against Sparrow's local hub on SQLite, with no setup.

## What Rookery does {#what_rookery_does}

- **Hosts.** Enrol a machine over SSH or from its own shell with a one-time invite. Then reach it through the hub with `rookery session`, `rookery file`, `rookery unit` and `rookery logs`.
- **Profiles.** A host's profile lists its type and the plugin features it gets. Applying it sends a bundle to the host, where Ansible runs locally and streams the log back.
- **Machines.** A *nest* with the Incus or Docker feature makes containers and virtual machines. Each new machine joins as a host and is applied, with no SSH.
- **Plugins.** Plugins come from folders and git repositories, pinned by commit. Their `plugin.heron` definitions add host features, provisioners and services, which people reach through views and the CLI.
- **Access.** People sign in at the server's own sign-in. Rookery keeps their grants on hosts and records and writes them into the hub's policy.
- **Apps.** Documents, issues, messages and sources are apps on Rookery's primitives: collections, entities, jobs, blobs, events, settings and sealing, which plugins' services use too.
- **Every client.** Every capability is a Sparrow facet. The CLI, a renderer that draws its views, and programs over HTTP, JSON-RPC, gRPC or Connect through the hub's bridges all make the same calls.

## Ways to bring in a host {#ways_to_bring_in_a_host}

- [Existing machine over SSH](#learn.deploy.ssh): `rookery host add` logs in once, copies the program over and enrols the host.
- [Machine from a provisioner](#learn.use.machines): Incus containers and VMs, and Docker containers, on one of your nests.
- [Cloud machine from a seed](#learn.deploy.cloud): cloud-init user data that downloads the program and joins with an invite.
- [Any machine, from its own shell](#learn.use.hosts.enrolling.from_the_hosts_shell): the line `rookery host invite` prints installs the program and joins.

## Status {#status}

<warning>
**Early software.** [Not in this version](#learn.reference.not_in_this_version) lists what is missing. Try an install in a virtual machine first.
</warning>

## Where to go next {#where_to_go_next}

- [How it fits together](#learn.start.concepts): The hub, the edge, rookeryd and the words these docs use.
- [Install Rookery](#learn.start.install): The client, a server, or a host.
- [Quick start](#learn.start.quick_start): From a fresh server to an applied host.
- [Command line](#cli): Every command and flag.

The [specification](#rookery.topology) states what each piece does.
