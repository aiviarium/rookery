<h1><a href="https://github.com/aiviarium/rookery"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/aiviarium/.github/main/brand/lockups/lockup-rookery.svg"><img src="https://raw.githubusercontent.com/aiviarium/.github/main/brand/lockups/lockup-rookery-light.svg" alt="Rookery" height="56"></picture></a><br><a href="https://github.com/aiviarium/rookery/actions/workflows/ci.yml"><img src="https://aiviarium-badges.helight.workers.dev/rookery/github/actions/workflow/status/aiviarium/rookery/ci.yml?branch=main&label=CI" alt="CI"></a> <a href="https://github.com/aiviarium/rookery/releases"><img src="https://aiviarium-badges.helight.workers.dev/rookery/github/v/release/aiviarium/rookery?include_prereleases" alt="Release"></a> <a href="#license"><img src="https://aiviarium-badges.helight.workers.dev/rookery/github/license/aiviarium/rookery" alt="License"></a></h1>
Provisioning and management for development machines.

Rookery installs and manages Ubuntu hosts: servers, workstations, laptops and
the Incus and Docker machines that nests make. It runs its own Nebula mesh,
signs people in itself, or through another OpenID provider, and speaks only
Sparrow: Rookery, every host and every client are nodes and clients of one
Sparrow hub. Hosts are applied from profiles with Ansible, locally on the host,
and plugins add features. The console is a web module that opens in the
Sparrow desktop app.

It's one program, `rookery`, written in Go: the CLI, the server's units, the
host daemon and the mesh.

Rookery is at an early stage, so try a profile on a machine from a nest before
real hardware.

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
rookery server install root@192.0.2.10   # the server, then this machine on its mesh, signed in
rookery host add forge root@192.0.2.20 --type nest --feature incus/server
rookery apply forge
rookery machine create box1 --provisioner incus/container --type workstation
rookery host list
```

From the server's own shell instead:

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sudo sh -s -- server --offline-ca-out /media/usb/rookery-ca
```

It ends with an invite: `rookery mesh join INVITE` on your machine joins the
mesh and signs in. A host Rookery can't reach over SSH enrols itself with
`curl … | sudo sh -s -- host INVITE`, with an invite from `rookery host invite`.

## Documentation

The documentation is at [aiviarium.helight.dev/rookery](https://aiviarium.helight.dev/rookery/), built with the spec from [aiviarium/specs](https://github.com/aiviarium/specs) (`rookery/`).

- [Getting started](https://aiviarium.helight.dev/rookery/learn/start/install/) installs Rookery and brings up a first host.
- [Using Rookery](https://aiviarium.helight.dev/rookery/learn/use/server/): the server, the mesh, hosts, profiles, machines, plugins and access.
- [Deploying](https://aiviarium.helight.dev/rookery/learn/deploy/routes/): enrolling over SSH, the join line and cloud-init.
- [Extending](https://aiviarium.helight.dev/rookery/learn/extend/plugins/): plugins, their features, data, and host and client halves.
- [Reference](https://aiviarium.helight.dev/rookery/learn/reference/box/): `box`, paths and units, names, and building from source.
- [Command line](https://aiviarium.helight.dev/rookery/learn/reference/cli/): every command and flag, from `rookery help --json`.

Working on Rookery itself: [AGENTS.md](AGENTS.md) and `make help`.

## Contributing and security

[CONTRIBUTING.md](.github/CONTRIBUTING.md) says what Rookery is meant to be and how
changes get in. A pull request starts with an issue. [SECURITY.md](.github/SECURITY.md)
says how to report a vulnerability and what is meant to be reachable from where.

## License

Licensed under either of the [Apache License, Version 2.0](LICENSE-APACHE) or
the [MIT license](LICENSE-MIT), at your option. Contributions are licensed the same way.

Code ported from other projects is credited in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

The tools that plugins install, such as coding tools and Unity, are separate
products under their vendors' terms. Rookery doesn't include them,
and a plugin downloads them from their vendors.
