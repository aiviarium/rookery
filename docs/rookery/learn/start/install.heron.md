# Install Rookery {#install}

Rookery is one program, `rookery`. The install script puts it in place and checks it against the release's `SHA256SUMS`. What it does next depends on what you pass it.

| You want | Run |
| --- | --- |
| The command line on your machine | `curl … \| sh` |
| A Rookery server on this machine | `curl … \| sudo sh -s -- server` |
| This machine as a host | `curl … \| sudo sh -s -- host INVITE` |

## The client {#the_client}

On Linux and macOS:

```bash
curl -fsSL https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.sh | sh
```

The script downloads the release asset for this machine from GitHub, such as `rookery-linux-amd64`. It checks the file against the release's `SHA256SUMS` and installs it as `~/.local/bin/rookery` (`/usr/local/bin/rookery` as root). It tells you when that directory is not on your `PATH`. `ROOKERY_INSTALL_DIR` picks another directory, and `ROOKERY_VERSION=v0.7.0` another release.

On Windows:

```powershell
irm https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.ps1 | iex
```

The script installs `rookery.exe`, checked in the same way. On Windows and macOS, `rookery` is a client: it signs in and calls the hub. The server and rookeryd need Linux.

Releases have the program for Linux on amd64 and arm64, macOS on amd64 and arm64, and Windows on amd64. Each is one file named `rookery-<os>-<arch>`, so you can also download one from the [releases](https://github.com/aiviarium/rookery/releases) and check it with `sha256sum -c SHA256SUMS --ignore-missing`.

Check it:

```bash
rookery version
rookery help
```

To update it later, run `rookery update`. It fetches the newest release for this machine, checks it against `SHA256SUMS` and that it runs, and puts it in place of the program you ran. `--to 0.9.1` takes another release, older ones too. On a server use `rookery server upgrade` instead, and hosts follow their server.

When the command line and the server it reaches don't fit, each command says so first, for example `Rookery serves rookery.hosts 2.0.0, and Rookery 0.4.0 needs ^1.4.0. Update Rookery.`, followed by what to run: `rookery update`, or `rookery server upgrade` when the server is the older one. A server one minor version older is only a warning: the command goes on, and what the newer version added is unavailable.

## A server {#a_server}

On a fresh Ubuntu 24.04 or 26.04 machine, as root:

```bash
curl -fsSL https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.sh | sudo sh -s -- server --admin-email you@example.com
```

The script installs the program as `/usr/local/bin/rookery` and runs `rookery server install` with the flags you give it. [The server](#learn.use.server) explains the install and its flags.

To install a server from your own machine instead, over SSH, use the client:

```bash
rookery server install root@203.0.113.10 --admin-email you@example.com
```

That ends with you signed in at the hub's public address. Add `--domain DOMAIN` for names of your own instead of sslip.io ones, or `--private --edge-address IP` for an edge on a private address only.

## A host {#a_host}

Take an invite from `rookery host invite` to the machine, and run this there as root:

```bash
curl -fsSL https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.sh | sudo sh -s -- host INVITE
```

The script installs the program and runs `rookery host join INVITE`. The machine needs outbound access to the server's edge. See [Hosts](#learn.use.hosts).

## The client's files {#the_clients_files}

| What | Where |
| --- | --- |
| Which hub to use and its pin | `~/.config/rookery/config.json` |
| The sign-in tokens | `~/.config/rookery/tokens.json` |
| Rookery's SSH key and the host keys it has seen, for `rookery host add` | `~/.config/rookery/ssh/` |

These are in the system's config directory for the user: `~/.config/rookery` on Linux, or `$XDG_CONFIG_HOME/rookery` when that is set. macOS and Windows have their own, such as `~/Library/Application Support/rookery`.

On the server itself, the client finds the hub from the server's own files when you have no config of your own. See [On the host](#learn.reference.on_the_host) for the server's and the hosts' files.
