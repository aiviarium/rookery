---
name: install-rookery
description: "Use when installing or setting up Rookery: the rookery CLI, a Rookery server (over SSH or from the server's own shell), enrolling hosts and nests for Incus and Docker machines, joining a person's machine to the mesh, installer media, and a server installed from a provider's rescue system. Covers the exact commands, what is destructive, and how to hand the server over to the user."
---

# Install Rookery

## What Rookery is

Rookery manages development machines on a Sparrow hub, over a Nebula mesh it
runs itself. Everything is one program, `rookery`: the CLI, the server's
units, the host daemon and the mesh. A set-up has these pieces:

| Piece | What it is |
| --- | --- |
| `rookery` CLI | On the user's machine (Linux, macOS, Windows). It signs in through the browser and reaches the hub on the server's client edge; it joins the mesh in user space for tunnels |
| Rookery server | Ubuntu 24.04 with the units `rookery-mesh` (Nebula, the lighthouse), `rookery-hub` (the Sparrow hub), `rookery-serve` (Rookery itself), and Postgres, Zitadel and its login pages in Docker containers |
| Host | A machine running `rookeryd` (unit `rookeryd`) and Nebula (unit `rookery-mesh`), enrolled with `host add` or `host join`. Its type is `managed`, `workstation` or `nest` |
| Nest | A host whose features `incus/server` or `docker/engine` install Incus or Docker. After its apply it offers the provisioners `NEST-incus-container`, `NEST-incus-vm` and `NEST-docker-container` |
| Machine | A container or VM a nest makes with `rookery machine create`. It joins as a host by itself, with no SSH |

## Where to look things up

| Path | Answers |
| --- | --- |
| `docs/content/docs/(guide)/start/install.mdx` | Installing the CLI, a server or a host with `install.sh` |
| `docs/content/docs/(guide)/start/quick-start.mdx` | A server and a first host, from a laptop |
| `docs/content/docs/(guide)/use/server.mdx` | The install's steps and flags, the firewall, `server status` and `server doctor` |
| `docs/content/docs/(guide)/use/mesh.mdx` | Invites, `mesh join`, the offline CA |
| `docs/content/docs/(guide)/use/hosts.mdx` | `host add`, `host invite`, `host join` |
| `docs/content/docs/(guide)/use/machines.mdx` | Nests, provisioners and machines |
| `docs/content/docs/(guide)/deploy/usb.mdx` | The installer media |
| `docs/content/docs/(guide)/use/break-glass.mdx` | Getting back in when the hub, Zitadel or the firewall is in the way |
| `recipes/rescue-install/README.md` | Ubuntu from a provider's rescue system |
| `rookery/plugins/incus/guide.md`, `rookery/plugins/docker/guide.md` | The features `incus/server` and `docker/engine`, and the machines' arguments |
| `rookery COMMAND --help` | Every flag, from the program itself |

## Choosing a set-up

| The user has or wants | Follow |
| --- | --- |
| Only the CLI, for a server someone else runs | [The CLI](#the-cli), then `rookery mesh join INVITE` with an invite from an admin |
| A server, reachable over SSH from their machine | [A server over SSH](#a-server-over-ssh). This is the default: the offline CA stays on their machine |
| A server they can only reach from its own shell or console | [A server from its own shell](#a-server-from-its-own-shell) |
| A rented dedicated server whose installer fails | [`rescue-install`](#rescue-install) first |
| A server for many machines | Enrol it as a [nest](#hosts-and-nests) of an existing server |
| One machine that is the server and makes machines too | Add `--nest` to its `server install` (below) |
| A laptop or desktop to install from scratch | [Installer media](#installer-media) |

`server install --nest` also makes the server a nest of its own, the host
named by its host name (`--nest-name NAME`), with `incus/server` and
`docker/engine` (`--nest-feature F`, repeatable, replaces them). It enrols
the server on its local socket, runs `rookeryd` on the server's own Nebula
(no second Nebula), applies the nest once and waits for the apply. It works
on a server installed already: run the same install command again with
`--nest`. An existing Incus keeps its pools, networks and instances, and
Docker is not restarted. A plain rerun keeps the nest as it is. Never make
a relay or edge host a nest unless the user asks: machines belong on the
big machine. Members with `use` on the server's host act as its agent there,
so grant it to admins only.

## The CLI

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sh
```

It puts the release's binary for this system, checked against the release's
`SHA256SUMS`, in `~/.local/bin` (`/usr/local/bin` as root, or
`ROOKERY_INSTALL_DIR`). `ROOKERY_VERSION=v0.7.0` picks a release. On Windows:

```powershell
irm https://raw.githubusercontent.com/aiviarium/rookery/main/install.ps1 | iex
```

Check it with `rookery --version`.

## A server over SSH

Needs: a fresh Ubuntu 24.04 server with systemd, root over SSH with a key,
enough free disk in `/var/lib` for the images and databases, and the CLI on
the user's machine.

```bash
rookery server install root@192.0.2.10 --admin-email owner@example.com
```

It makes the offline CA on the user's machine (in
`~/.config/rookery/servers/ADDRESS`), copies the binary over, runs the install
there, confirms the firewall from a new SSH connection, then joins this machine
to the mesh (for tunnels) and opens the browser to sign in at the hub's client
edge.

The edge is where people reach the hub and Zitadel without Nebula. Ask the
user which they want:

| Set-up | Flags | DNS and certificates |
| --- | --- | --- |
| Public on sslip.io (default) | none | `hub.192-0-2-10.sslip.io`, `id.192-0-2-10.sslip.io`; Let's Encrypt, no DNS work |
| Public on their domain | `--domain D`, or `--hub-name H --identity-name I` | A records for both names to the server, the hub's DNS-only (no Cloudflare proxy); Let's Encrypt over HTTP-01 on port 80 |
| Another tunnel (Tailscale) | `--edge-address 100.x.y.z --domain D` | Rookery's CA; clients trust `/etc/rookery/ca.pem` |
| Behind a relay VPS | `--relay MESH-IP --domain D` (the VPS enrolled as a host first) | Names to the VPS; the VPS forwards 80, 443, 7443 over Nebula (nftables in `use/server.mdx`) |
| Mesh only | `--private` | Rookery's CA; people join the mesh |

Running the install again with other edge flags switches the server over;
people sign in again. `--plan` prints what it would do
and changes nothing; run it first when the user is unsure. `--device` signs in
with a code on another device, `--no-login` joins without signing in. Running
the same command again is safe: each step checks first and changes only what's
missing, so a run that stopped halfway resumes.

Afterwards have the user copy the offline CA somewhere safe:

```bash
rookery mesh ca export --out /media/usb/rookery-ca --server 192.0.2.10
```

## A server from its own shell

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sudo sh -s -- server --offline-ca-out /media/usb/rookery-ca
```

The flags after `server` go to `rookery server install`. There is no other
machine for the offline CA, so the user picks one:

- `--offline-ca-out PATH` writes the offline CA as `PATH.crt` and `PATH.key`,
  ideally onto a USB stick. **The key must leave the server afterwards.** Ask
  the user where it goes.
- `--single` keeps both CAs on the server. Whoever holds the server then holds
  every identity on the mesh. Only for a lab, and only when the user agrees.

The install ends with the hub's address and pin and a desktop link. On the
user's machine, `rookery login --hub https://HUB:7443 --pin PIN` signs in on
the edge, and the `sparrow://connect` link adds the hub to the Sparrow desktop
app. It also prints a one-time invite: `rookery mesh join INVITE` there joins
the mesh, for tunnels. On the server itself, `rookery login --device` then
`rookery host list` works.

`--yes` takes every default and asks nothing. Without Zitadel:
`--oidc-issuer URL --oidc-client ID` uses another OpenID provider.

## What the server install changes

Tell the user before running it, and get their go-ahead:

- **A host firewall** (nftables, table `rookery_fw`): only SSH (port 22),
  Nebula's UDP 4242 and the edge (TCP 80 and 443, TCP and UDP 7443 on the edge's
  address) are open from outside. It reverts by itself after 3 minutes
  unless `rookery server firewall confirm` runs from a new SSH connection. The
  install over SSH does that for you. From the server's shell, confirm it from a
  second SSH session, or it reverts. `rookery server firewall revert` removes
  it. Anything else the server served publicly is cut off.
- **bubblewrap** from Ubuntu's packages, when missing and available: plugin
  definitions are evaluated in its jail. The install goes on without it.
- **Docker** from Ubuntu's packages (`docker.io`), when missing, and the
  containers `rookery-postgres`, Zitadel, its login pages and a proxy.
- **The system account `rookery`**, `/etc/rookery`, `/var/lib/rookery` and its
  `secrets/`, the units, the mesh's names in `/etc/hosts`, and Bun at
  `/usr/lib/rookery/bun`.
- **It refuses** to start when the preflight finds problems: not root,
  an Ubuntu release other than 24.04 or 26.04, no systemd, an `--address` that isn't this
  machine's, too little disk, no Docker and no apt, no TUN device. It lists
  every problem with its fix; fix them, don't work around them.

## Hosts and nests

From a machine signed in to the server:

```bash
# Over SSH, once: Rookery installs itself there and the host joins the mesh.
rookery host add big root@192.0.2.20 --type nest --feature incus/server --feature docker/engine
rookery apply big
```

`host add` uses the user's SSH key (`--key FILE`, or `--password-stdin` for a
password that logs in once). It copies the binary over and runs `rookery host
join` there with a one-time invite. After that no SSH is used.

From the host's own shell, for a machine Rookery can't reach (behind NAT, a
laptop):

```bash
rookery host invite big --type nest --feature incus/server    # on a signed-in machine; valid for an hour, once
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sudo sh -s -- host INVITE
```

Then `rookery apply big`. After a nest's apply, `rookery provisioner list`
shows its provisioners, and machines come from them:

```bash
rookery machine create box1 --provisioner big-incus-container --type workstation
```

The features never erase a disk: the Incus pool is made in a folder, or on a
source the user names (`--feature incus/server:pool_driver=btrfs,pool_source=/srv/incus`).
An Incus or Docker set up before keeps its pools, networks, containers and
guests. VMs need KVM; on a rented virtual server without it use
`incus/server:virtual_machines=false`.

## A person's machine

An admin makes an invite, valid for a day:

```bash
rookery mesh invite --name alice-laptop
```

On the person's machine, after installing the CLI: `rookery mesh join INVITE`.
It embeds Nebula in user space, so it needs no root. `--system` runs system
Nebula as a service instead, for browsers and other programs (needs root).
People sign in at Zitadel; add them there, and grant them hosts in the console.

## `rescue-install`

Installs Ubuntu 24.04 on a server from its provider's rescue system, on two
disks as a RAID 1 (one disk works without RAID).

**It erases the disks. Confirm with the user which server and which disks, and
that the data is backed up, before you run it.** The script asks for the host
name before it wipes them; `--yes` skips that, so never use it without the
user's say-so.

```bash
curl -fsSL https://github.com/aiviarium/rookery/archive/refs/heads/main.tar.gz \
  | tar xz --strip-components=1 --wildcards '*/recipes'
cd recipes/rescue-install
./install.sh --disks /dev/nvme0n1,/dev/nvme1n1 --key ~/.ssh/authorized_keys --hostname big
```

Find the disks with `lsblk` first. Then the user boots the server from its
disk, and from their own machine runs `rookery server install root@ADDRESS`
or `rookery host add NAME root@ADDRESS`. With `--invite FILE`, the server
enrols itself as a host on its first boot; make the file with `rookery host
invite NAME --type nest --expires 24h --json | jq -r .token > FILE`.

## Installer media

```bash
rookery media fetch --dir ~/iso
rookery host invite garage-laptop --type workstation --expires 24h --json | jq -r .token > invite.txt
rookery media build --source ~/iso/ubuntu-*.iso --out garage-laptop.iso --invite-file invite.txt
rookery media flash garage-laptop.iso --device /dev/sdX
```

**`media flash` erases the stick, and the machine that boots the media erases
one of its disks and installs without asking.** `flash` only writes to a whole
removable disk with nothing mounted, and asks for the device's path to be
typed; confirm the device with the user (`lsblk`), and never pass `--yes`.
Confirm which machine will boot it, and that its disk may be erased.

## Checking and fixing

| Command | Where | Says |
| --- | --- | --- |
| `rookery server status` | The server | What runs, and what is unhealthy |
| `rookery server doctor` | The server | Each problem with the command that fixes it |
| `rookery mesh status` | Any machine | This machine's place on the mesh |
| `rookery host list`, `rookery host status HOST` | A signed-in machine | The hosts and how they are doing |
| `journalctl -u rookery-hub -u rookery-serve -u rookery-mesh` | The server | The units' logs |

| Symptom | What to do |
| --- | --- |
| The preflight refuses | Fix each listed problem; it names the fix |
| Locked out after the install | The firewall reverts within 3 minutes unless confirmed. Otherwise the provider's console, then `rookery server firewall revert` |
| Sign-in fails, the hub or Zitadel is down | On the server, `rookery` reaches `rookery serve` over its local socket without a token: `rookery host list --local`, `rookery mesh invite --local` |
| A host shows offline | `rookery host status HOST`, then on the host `systemctl status rookeryd rookery-mesh` |
| VMs fail on a rented virtual server | They need KVM: `incus/server:virtual_machines=false` and containers |

## Hand the server over to the user

Don't stop at "it is installed". Make sure the user can get in:

1. Their own machine is signed in: over SSH the install did it; from the
   server's shell they run `rookery login --hub URL --pin PIN` as the install
   printed, and `rookery mesh join INVITE` for tunnels (once, for a day). Give
   them the desktop link from `rookery server status` for the Sparrow app.
2. `rookery host list` works for them.
3. The first admin is the email given to the install. Its first password is
   in `/var/lib/rookery/secrets/zitadel-admin-password` on the server,
   readable by root. **Tell the user where it is and let them read it
   themselves; don't print it.**
4. The offline CA is somewhere safe and not on the server (`rookery mesh ca
   export`, or the `--offline-ca-out` key moved off).

## Rules for the agent

- Never read, print or copy files in `/var/lib/rookery/secrets`, invites
  beyond handing them to the user, or the offline CA's key. Keep secrets out of
  argv where a file or standard input works (`host join -`,
  `--password-stdin`), out of logs and out of the repository.
- Ask before anything destructive: wiping disks, flashing media, the server
  install's firewall on a server that serves other things, `--single`.
- Verify before you report: `rookery server status` on the server, `rookery
  host list` from the user's machine.
- Use the commands here and in `--help`. If a step isn't documented, ask.
