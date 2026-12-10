# The server {#server}

A Rookery server is one Ubuntu 24.04 or 26.04 machine with systemd. `rookery server install` sets it up, either from the server's own shell or from your machine over SSH. Both run the same steps: the remote form copies the program to the server and runs the local form there.

## Install steps {#install_steps}

1. **Preflight.** It checks the system, root, systemd, the TUN device, free disk space, free ports and the address. It lists the problems it finds at once, each with its fix.
2. **Plan.** It prints what it will install and change. `--plan` stops here.
3. **Questions.** It asks only for the first admin's email when `--admin-email` is missing. `--yes` asks nothing.
4. **Steps.** Each step checks first and changes only what is missing, so a run that stopped halfway is resumed by running it again.
5. **Result.** The hub's address and pin, the first admin's invite link, and a host invite.

| Step | Installs |
| --- | --- |
| account, directories | The system account `rookery`, `/etc/rookery` and `/var/lib/rookery` with its `secrets` directory |
| binary | The program as `/usr/local/bin/rookery`, and the `sparrow` program of the matching Sparrow release as `/usr/lib/rookery/sparrow` |
| database | Ubuntu's `postgresql` package, with the role and database `rookery`, reached over its Unix socket with no password; with `--database URL`, your own Postgres instead |
| secrets | The sealing key and the hub's keys, one file each, readable by root or the `rookery` account only |
| certificates | Rookery's own CA (`/etc/rookery/ca.pem`) and the hub's certificate for the edge's names, from Let's Encrypt when it can reach the edge |
| server config, systemd units | `/etc/rookery/server.json`, and the units `rookery-hub` and `rookery` |
| hub and serve | Waits until `rookery serve` is linked to the hub, and turns on the hub's bridges |
| nest | With `--nest`, or on a server that is one: the server as a nest host of its own, with `rookeryd` linked to the hub, applied once (below) |
| firewall | nftables: from outside, only SSH on port 22 and the edge |
| invite | The first admin's invite link, and a one-time host invite, valid for a day |

## Flags {#flags}

| Flag | Default | Does |
| --- | --- | --- |
| `--admin-email ADDRESS` | asked | The first admin's login at the server's sign-in |
| `--address IP` | the address of the default route | The server's public address, which the edge uses by default |
| `--domain DOMAIN` | sslip.io | Name the hub `hub.DOMAIN` and the sign-in `id.DOMAIN` |
| `--hub-name NAME`, `--identity-name NAME` | `hub.DOMAIN`, `id.DOMAIN` | Name them one by one, for example `--hub-name hub.cloud.example.com --identity-name idp.example.com` |
| `--edge-address IP` | `--address` | The address the edge listens on, such as the server's Tailscale address |
| `--relay` | | A relay carries the edge: its relay link is read from standard input or a prompt |
| `--private` | off | The edge is on a private address only, such as a LAN, WireGuard or Tailscale one, given with `--edge-address` |
| `--hub-port N` | 7443 | The hub's port, TCP and UDP |
| `--identity-port N` | 443 | The sign-in's HTTPS port |
| `--database URL` | Ubuntu's Postgres | Keep everything in your own Postgres; its password is read from standard input |
| `--nest` | off | Make the server a nest of its own, which makes machines here. A server that is one stays one |
| `--nest-name NAME` | the host name | With `--nest`: the server's host name in Rookery |
| `--nest-feature F` | `incus/server`, `docker/engine` | With `--nest`: the nest's features, repeatable |
| `--no-invite` | | Don't make an invite at the end |
| `--no-firewall-confirm` | | Leave the firewall to revert unless you confirm it, below |
| `--plan`, `--yes` | | Print the plan only; take every default |

Over SSH, these apply as well: `--binary FILE` gives the Linux program for the server, which you need when your own machine is not Linux on the same architecture. `--ssh-key`, `--ssh-option`, `--device`, `--no-browser` and `--no-login` change how it logs in and signs you in.

## The edge {#the_edge}

People reach the hub and the sign-in pages on the server's client edge, with nothing to trust by hand. Hosts and machines reach the same edge over their own links. By default the edge is the server's public address, and its names come from [sslip.io](https://sslip.io), which answers a name with the address in it. A server at 192.0.2.10 gets these:

| Part | URL |
| --- | --- |
| Hub | `https://hub.192-0-2-10.sslip.io:7443` |
| The sign-in, the issuer | `https://id.192-0-2-10.sslip.io` |

The server fetches the edge's certificates from Let's Encrypt over HTTP-01 on port 80, and renews them.

```bash
rookery server install root@192.0.2.10 --domain cloud.example.com --admin-email ada@example.com
```

That needs two DNS records, both pointing at the edge: `hub.cloud.example.com A 192.0.2.10` and `id.cloud.example.com A 192.0.2.10`. The hub's record must be DNS only, since a proxy such as Cloudflare's carries neither UDP 7443 nor WebTransport. The identity provider's may sit behind Cloudflare's proxy, because the certificate comes over HTTP-01 only. Set Cloudflare's SSL mode to Full (strict), and don't redirect `/.well-known/acme-challenge/` on port 80. On the server itself both names point at its edge address in `/etc/hosts`, so the hub's token checks stay on the machine.

On the edge, everyone signs in.

Programs call every facet over HTTP, JSON-RPC, gRPC and Connect through the hub's bridges too, and API explorers read the hub's OpenAPI and OpenRPC documents and gRPC reflection. See [Reaching Rookery](#learn.use.reach).

| Set-up | Flags | Certificates |
| --- | --- | --- |
| Public, the default | none, or `--domain` | Let's Encrypt |
| Another tunnel, such as Tailscale | `--edge-address 100.101.102.103 --domain D` | Rookery's CA, since Let's Encrypt can't reach the address. Clients trust `/etc/rookery/ca.pem` |
| Behind a relay host | `--relay` with the relay link, `--domain D` | Let's Encrypt, through the relay |
| Private, such as a LAN or Tailscale address | `--private --edge-address IP` | Rookery's CA |

Running the install again with other edge flags switches the server over. The sign-in takes the new name with its accounts, so people sign in again and keep them. Tokens from the old name stop working.

### A relay host {#a_relay_host}

A small VPS can stand in front of the server, so the server's own address is in no DNS. Install the relay on the VPS first, there or over SSH:

```bash
rookery relay install root@198.51.100.5
```

It installs the relay as a service, with a firewall that admits only SSH, 80, 443, the hub's port and the link's port, and prints a relay link once: the relay's address and link port, the pin of its key and a one-time pairing token.

Then install the server with `--relay`, paste the link when it asks, and give the domain whose names point at the VPS:

```bash
rookery server install root@203.0.113.10 --domain cloud.example.com --relay
```

The relay's public address becomes the edge address, so `hub.cloud.example.com` and `id.cloud.example.com` point at the VPS. The server dials out to the relay and keeps that link up, and the relay forwards the edge's ports over it. The relay only carries bytes: TLS and QUIC run end to end between each client and the server. The server's firewall stays closed but for SSH.

## The server as a nest {#the_server_as_a_nest}

On one big machine, the server can make machines itself. Add `--nest` to the install, the first time or on a server that runs already:

```bash
rookery server install root@203.0.113.10 --admin-email you@example.com --nest
```

The install adds the server as the `nest` host named after its host name, on the local socket, with the features `incus/server` and `docker/engine`. It writes `/etc/rookery/host.json` and starts `rookeryd`, which links to the hub as any host does. Then it applies the profile once and waits for the apply. An Incus that is set up already keeps its storage pools, networks and instances, and Docker is not restarted. Machines made here link to the hub as any host does. Change the nest's profile later with `rookery profile set` and `rookery apply`, as for any nest.

A rerun keeps the nest as it is. To stop it being one, `rookery host remove NAME`, then run the install again with `--nest=false`: it stops `rookeryd` and removes `host.json`. The server's host is the control host, so whoever holds `use` on it acts as its agent there: grant it to admins only.

## The firewall {#the_firewall}

The install loads an nftables table, `rookery_fw`, from `/etc/rookery/firewall.nft`. From outside it lets in SSH on port 22, DHCP and the edge, and everything else is dropped. The edge is the hub's port, TCP and UDP, on the edge's address. Docker publishes the proxy's port 443, and with Let's Encrypt its port 80, on that address only. Postgres is on loopback only, and with `--private` the edge is on the private address, while behind a relay only SSH is open. On a server that is a nest, the Incus bridges (`incusbr*` and every bridge Incus manages when the install runs) get DHCP and DNS from the server too; the machines' other traffic passes forward. A bridge made later is let in by the next install run.

The table is loaded with an automatic revert after 3 minutes. Unless told otherwise, the install confirms it at once. With `--no-firewall-confirm`, open a new SSH connection to the server and confirm it from there, which shows that SSH still works:

```bash
sudo rookery server firewall confirm
```

`sudo rookery server firewall revert` removes it.

## Status and doctor {#status_and_doctor}

```bash
sudo rookery server status
sudo rookery server doctor
```

`status` shows each part of the server. That is the units and the containers, the hub with its address and pin, the edge with its certificate and the connect link, the database, and `rookery serve` with its version and the hub document's revision. The sign-in follows. `--json` prints the same as JSON. `doctor` checks the same and prints, for each problem, the command that fixes it. Both need root or the `rookery` account.

## The units {#the_units}

| Unit | Runs |
| --- | --- |
| `rookery-hub.service` | `rookery hub --config /etc/rookery/server.json`, as `rookery` |
| `rookery.service` | `rookery serve --config /etc/rookery/server.json`, as `rookery` |
| `rookery-firewall.service` | Loads the firewall at boot |
| `rookeryd.service` | On a server that is a nest: the server's own host |

The units' logs are `journalctl -u UNIT`.

To restart one, `sudo systemctl restart rookery`. Hosts and their terminals keep running while `rookery serve` restarts, since data paths go through the hub only.

`sudo rookery server uninstall` stops and removes the units, the hub's program and the server's names in `/etc/hosts`. It keeps `/etc/rookery`, `/var/lib/rookery` and the firewall, so `rookery server install` brings the same server back. `--purge` removes those and the `rookery` account too, after asking; `--yes` answers for you. The `rookery` program stays while `rookeryd` runs it. From your own machine, `rookery server uninstall root@ADDRESS` does the same over SSH; it asks for a `--purge` there, before anything on the server changes.

## Upgrading {#upgrading}

```bash
rookery server upgrade
rookery server upgrade --to 0.9.1
```

`rookery server upgrade` upgrades the server to the newest release, or to the one `--to` names. It works from any machine you are signed in on as an admin, with no shell on the server. On the server as root it works without the hub, which is what to use when the hub or `rookery serve` is what is broken. The console does the same through `Server.upgrade` on `rookery.server`.

The upgrade follows these steps, and the command shows each as it happens:

1. It fetches the program for the server's system from the release source and checks it against the release's `SHA256SUMS`. A release without a matching sum is refused.
2. It runs the new program once with `--version`, to see that it starts here.
3. It keeps the old program as `/usr/local/bin/rookery.previous`, and copies `server.json` and the units to `/var/lib/rookery/upgrade/before`.
4. It replaces the program, rewrites the units, refreshes the builds for the hosts that run another system, and restarts `rookery-hub` and `rookery-serve`.
5. It waits for the server to run the new version and to be linked to the hub again. If it is not within a few minutes, it puts the old program, `server.json` and the units back, restarts the server, and reports that the upgrade did not hold.

Before it starts, the server reads the release's `release.json`, checked against its `SHA256SUMS`, and checks every plugin installed from a source against it: the plugin's `requires.rookery` against the release's plugin API, and each of its `requires.capabilities` against the capabilities the release offers. A plugin that would stop working blocks the upgrade, and so does a release without `release.json`, since nothing can be checked against it. The command, and `Server.upgrade`, then refuse and name each blocker, for example:

```
Rookery 0.4.0 has plugin API 2.0.0, and the installed plugin shelf 1.2.0 needs ^1.1.0: it would stop working. Update the plugin's source first, or upgrade with force.
```

Accept a newer release of the plugin first, or run `rookery server upgrade --force` to go ahead anyway. `rookery server status` and the `rookery.server` facet show the newest release's blockers before anyone asks for the upgrade. Built-in plugins follow the program, so they never block one. An upgrade on the server as root, without the hub, can't read the installed plugins and doesn't check them.

`rookery server status` says how the last upgrade came out, `done` or `rolledBack` or `failed`, with the reason. The command waits for that and exits with an error unless it is `done`. Hosts follow the server's version as they did before: they upgrade their own `rookeryd` to the server's once the server runs the new version.

The server cannot replace its own program, since `rookery serve` runs as the `rookery` account. It asks for the upgrade by putting a request file in a folder only it can write. `rookery-upgrade.path` sees the file and starts `rookery-upgrade.service` as root. That service does not trust the file: it takes only the wanted version from it, and fetches and checks the release itself. A request that is not valid is deleted and ignored.

A server installed by a release before this one has no `rookery-upgrade.path`, so `canUpgrade` is false in the status and `Server.upgrade` refuses. Run `rookery server install` on it once, with the new program, and the unit is there for every upgrade after that. Until then, run the install again to upgrade.

### The install's flags are kept {#the_installs_flags_are_kept}

The install saves what it was given in `install` in `/etc/rookery/server.json`: the address, the admin's email address, the domain and names, the ports, the identity provider, `--private`, `--relay` and the nest. It leaves out what only matters the first time, which is `--images`, `--bun` and the firewall's confirmation, and it holds no secret. Run on the server, `rookery server install` and `rookery server install --plan` start from those answers, and a flag changes one of them. `--domain ''` or `--nest=false` clears one. Run from another machine as `rookery server install root@ADDRESS`, the install on the server starts from its own saved answers in the same way. A server installed with an earlier release has none saved: give the flags once more.
The install saves what it was given in `install` in `/etc/rookery/server.json`: the address, the admin's email address, the domain and names, the ports, the identity provider, `--private`, `--relay` and the nest. It leaves out what only matters the first time, which is `--images`, the offline CA, `--single` and the firewall's confirmation, and it holds no secret. Run on the server, `rookery server install` and `rookery server install --plan` start from those answers, and a flag changes one of them. `--domain ''` or `--nest=false` clears one. Run from another machine as `rookery server install root@ADDRESS`, the install on the server starts from its own saved answers in the same way. A server installed with an earlier release has none saved: give the flags once more.

### Seeing what is newer {#seeing_what_is_newer}

The server reads its release source every six hours and keeps what it found. From any machine you are signed in on, `rookery server status` shows the version the server runs and the newest release. `rookery server check` reads the source now. The console shows the same through `rookery.server`: `Server.status` answers the version, the newest release, when it was checked, why a check failed, and whether the server upgrades itself.

```bash
rookery server status
rookery server check
rookery server auto-upgrade on
```

The server upgrades itself only after an admin turns that on with `rookery server auto-upgrade on` or `Server.setAutoUpgrade`. It then upgrades when a check finds a newer release, once per release: a release that did not hold is not tried again until a newer one is out. It never upgrades by itself past a blocker.

Releases come from the `aiviarium/rookery` repository on GitHub. To use a mirror or another repository, set `release` in `/etc/rookery/server.json`:

| Setting | Holds |
| --- | --- |
| `release.repo` | `OWNER/NAME` on GitHub |
| `release.url` | A mirror: a folder with a file `latest` that holds the newest version, and a folder for each version, such as `v0.9.0`, with `SHA256SUMS` and the files `rookery-linux-amd64` and the like |

## On Docker {#on_docker}

On a machine that has only Docker, such as a laptop with Docker Desktop, the server runs as a Compose project:

```bash
rookery server install --docker ~/rookery --local-host --domain localhost
```

The folder holds the Compose project. Its service `rookery` runs the image `ghcr.io/aiviarium/rookery`, and `rookery server run` in it runs the hub and `rookery serve` with the sign-in, starting a part again when it stops. Its service `postgres` runs the official Postgres image, with its password in a file of the volume `etc`. The configuration is in the volume `etc` and the state in the volume `state`, so a recreated container keeps the server. With `--local-host` a second container, `host`, is a nest of the server with the feature `docker/engine`, so that you can make a machine straight away.

No container gets the machine's Docker socket. An upgrade, from `rookery server upgrade` or the server's own auto-upgrade, keeps the release's programs in the `state` volume and restarts the parts on them, as on a systemd server, and returns to the previous ones when the server doesn't come up healthy. To move the project's image too:

```bash
rookery server upgrade --docker ~/rookery --image
```

| Command | Does |
| --- | --- |
| `rookery server status --docker ~/rookery` | The containers, the parts `rookery server run` keeps, the image's version and the version that runs, and the endpoints |
| `rookery server backup --docker ~/rookery` | The same archive as any other server's |
| `rookery server uninstall --docker ~/rookery` | Removes the containers and keeps the volumes and the folder; `--purge` removes those too, after asking |

## The database {#the_database}

`rookery serve` keeps everything in one database: hosts, profiles, hub links, plugins, grants, jobs, secrets, the audit log, people and their accounts, and the apps' documents, issues and messages. A server uses Postgres, Ubuntu's own unless `--database` names yours. Blobs are files under `/var/lib/rookery/blobs`, or in S3-compatible storage. Secrets in the database are sealed with the key in `secretKeyFile`. Only one `rookery serve` uses a database at a time: a second fails at start and says so.

A server of a release before the one database keeps its state in `serve/rookery.db` in its data directory. This release doesn't start on it and doesn't upgrade it: install the server afresh and enrol its hosts again.

## On your own machine {#on_your_own_machine}

Without a server, `rookery serve` runs on your machine against Sparrow's local hub, with no setup:

```bash
sparrow hub &       # the local hub, on 127.0.0.1:7443
rookery serve       # Rookery, with SQLite in ~/.local/state/rookery
rookery host list   # the CLI finds the local hub by itself
```

You are its one administrator, by the key `sparrow hub` made for you; there is no sign-in. The local hub listens on loopback only, so the only host it takes is the machine itself.
