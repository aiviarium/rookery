# Rookery

[![CI](https://github.com/aiviarium/rookery/actions/workflows/ci.yml/badge.svg)](https://github.com/aiviarium/rookery/actions/workflows/ci.yml)

Provisioning and management for development machines, on
[Sparrow](https://github.com/aiviarium/sparrow).

Rookery installs and manages Ubuntu hosts: servers, workstations, laptops and
the Incus and Docker machines that nests make. Rookery, every host and every
client are nodes and clients of one Sparrow hub, which the server serves on an
edge and signs people in to itself or through another OpenID provider. Hosts
are applied from profiles with Ansible, locally on the host, and plugins add
features. It's one program, `rookery`, written in Go: the CLI, the server's
units and the host daemon.

Rookery is at an early stage, so try a profile on a machine from a nest before
real hardware.

Rookery's platform, formerly Magpie, holds the application primitives
(collections, entities, jobs, schedules, hooks, connections, blobs, events,
settings and sealing) behind storage interfaces, on Postgres or SQLite, and
the first-party apps built on them: documents, issues and messages. It is in
[`rookery/platform/`](rookery/platform/README.md), part of the rookery
module, with its own program and installer for now.

## Install

The CLI, on Linux or macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sh
```

The script installs the latest release to `~/.local/bin` after checking it
against the release's `SHA256SUMS`. On Windows:

```powershell
irm https://raw.githubusercontent.com/aiviarium/rookery/main/install.ps1 | iex
```

## Quick start

From your machine, onto a fresh Ubuntu 24.04 server you reach as root over SSH:

```bash
rookery server install root@192.0.2.10   # the server, then this machine signed in at its edge
rookery host add forge root@192.0.2.20 --type nest --feature incus/server
rookery apply forge
rookery machine create box1 --provisioner incus/container --type workstation
rookery host list
```

From the server's own shell instead:

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sudo sh -s -- server
```

It ends with the hub's address on the edge: `rookery login URL` on your machine
signs in there. A host Rookery can't reach over SSH enrols itself with
`curl … | sudo sh -s -- host INVITE`, with an invite from `rookery host invite`.

## Documentation

The pages are in [`docs/rookery/`](docs/rookery/learn/overview.heron.md), beside the spec
they describe in [`spec/rookery/`](spec/rookery/).

- [Getting started](docs/rookery/learn/start/install.heron.md) installs Rookery and brings up a first host.
- [Using Rookery](docs/rookery/learn/use/server.heron.md): the server, the edge, hosts, profiles, machines, plugins and access.
- [Deploying](docs/rookery/learn/deploy/routes.heron.md): enrolling over SSH, the join line and cloud-init.
- [Extending](docs/rookery/learn/extend/plugins.heron.md): plugins, their features, data, and host and client halves.
- [Reference](docs/rookery/learn/reference/building.heron.md): paths and units, names, and building from source.

## Building

Rookery builds against a checkout of Sparrow beside it, at the commit in
[`sparrow.rev`](sparrow.rev):

```bash
git clone https://github.com/aiviarium/sparrow
git -C sparrow checkout "$(cat rookery/sparrow.rev)"
cd rookery && scripts/check -l   # the lanes; scripts/check go rookery platform runs three
```

[AGENTS.md](AGENTS.md) has the layout and the conventions.

## Contributing and security

[CONTRIBUTING.md](.github/CONTRIBUTING.md) says what Rookery is meant to be and how
changes get in. [SECURITY.md](.github/SECURITY.md) says how to report a
vulnerability and what is meant to be reachable from where.

## License

Licensed under either of the [Apache License, Version 2.0](LICENSE-APACHE) or
the [MIT license](LICENSE-MIT), at your option. Contributions are licensed the same way.

Code ported from other projects is credited in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

The tools that plugins install, such as coding tools and Unity, are separate
products under their vendors' terms. Rookery doesn't include them,
and a plugin downloads them from their vendors.
