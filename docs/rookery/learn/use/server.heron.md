# The server {#server}

A Rookery server is one Ubuntu 24.04 or 26.04 machine with systemd. `rookery server install` sets it up, either from the server's own shell or from your machine over SSH. Both run the same steps: the remote form copies the program to the server and runs the local form there.

## Install steps {#install_steps}

1. **Preflight.** It checks the system, root, systemd, the TUN device, free disk space, free ports and the address. It lists the problems it finds at once, each with its fix.
2. **Plan.** It prints what it will install and change. `--plan` stops here.
3. **Questions.** It asks only for the first admin's email when `--admin-email` is missing. `--yes` asks nothing.
4. **Steps.** Each step checks first and changes only what is missing, so a run that stopped halfway is resumed by running it again.
5. **Result.** The hub's address and pin, the identity provider, where the admin's password is, the link for the Sparrow desktop app, and a host invite.

| Step | Installs |
| --- | --- |
| account, directories | The system account `rookery`, `/etc/rookery` and `/var/lib/rookery` with its `secrets` directory |
| binary, bun | The program as `/usr/local/bin/rookery`, and Bun as `/usr/lib/rookery/bun`, for evaluating plugins and building their client halves |
| binary | The program as `/usr/local/bin/rookery` |
| mesh | The CAs, the server's certificate, the `rookery-mesh` unit, which is also the lighthouse, and the mesh's and the edge's names in `/etc/hosts` |
| docker, images | Docker from Ubuntu's packages, and the images of Zitadel and its database (Postgres), its login pages and the proxy in front of them |
| secrets | Keys and passwords, one file each, readable by root or the `rookery` account only |
| postgres, databases | Only with Zitadel: `rookery-postgres` on `127.0.0.1:5433`, with the database `zitadel`. `rookery serve` keeps its state in a SQLite file and uses no database server, so with `--oidc-issuer` the install makes no Postgres |
| certificates | Rookery's own CA (`/etc/rookery/ca.pem`) and the hub's certificate for the edge's names, from Let's Encrypt when it can reach the edge |
| zitadel, login pages, proxy, zitadel setup | Zitadel at its name on the edge, with Rookery's project, its roles, the apps and the first admin. The proxy fetches the edge's certificates from Let's Encrypt |
| server config, systemd units | `/etc/rookery/server.json`, and the units `rookery-hub` and `rookery-serve` |
| hub and serve | Waits until `rookery serve` is linked to the hub |
| nest | With `--nest`, or on a server that is one: the server as a nest host of its own, with `rookeryd` linked to the hub, applied once (below) |
| firewall | nftables: from outside, only SSH on port 22 and the edge |
| invite | A one-time host invite, valid for a day |

## Flags {#flags}

| Flag | Default | Does |
| --- | --- | --- |
| `--admin-email ADDRESS` | asked | The first admin, made in Zitadel |
| `--address IP` | the address of the default route | The server's public address, which the edge uses by default |
| `--domain DOMAIN` | sslip.io | Name the hub `hub.DOMAIN` and Zitadel `id.DOMAIN` |
| `--hub-name NAME`, `--identity-name NAME` | `hub.DOMAIN`, `id.DOMAIN` | Name them one by one, for example `--hub-name hub.cloud.example.com --identity-name idp.example.com` |
| `--edge-address IP` | `--address` | The address the edge listens on, such as the server's Tailscale address |
| `--relay` | | A relay carries the edge: its relay link is read from standard input or a prompt |
| `--private` | off | The edge is on a private address only, such as a LAN, WireGuard or Tailscale one, given with `--edge-address` |
| `--hub-port N` | 7443 | The hub's port, TCP and UDP |
| `--identity-port N` | 443 | Zitadel's HTTPS port |
| `--postgres-port N` | 5433 | Zitadel's Postgres port on `127.0.0.1`. Unused with `--oidc-issuer` |
| `--oidc-issuer URL`, `--oidc-client ID`, `--oidc-audience A` | Zitadel | Use another OpenID provider and leave Zitadel out |
| `--images FILE` | pull | Load the container images from `docker save` output, for a server without internet |
| `--nest` | off | Make the server a nest of its own, which makes machines here. A server that is one stays one |
| `--nest-name NAME` | the host name | With `--nest`: the server's host name in Rookery |
| `--nest-feature F` | `incus/server`, `docker/engine` | With `--nest`: the nest's features, repeatable |
| `--no-invite` | | Don't make an invite at the end |
| `--no-firewall-confirm` | | Leave the firewall to revert unless you confirm it, below |
| `--plan`, `--yes` | | Print the plan only; take every default |

Over SSH, these apply as well: `--binary FILE` gives the Linux program for the server, which you need when your own machine is not Linux on the same architecture. `--ssh-key`, `--ssh-option`, `--device`, `--no-browser` and `--no-login` change how it logs in and signs you in.

## The edge {#the_edge}

People reach the hub and the sign-in pages on the server's client edge, with nothing to trust by hand. Hosts and machines reach the same edge over their own links. By default the edge is the server's public address, and its names come from [sslip.io](https://sslip.io), which answers a name with the address in it. A server at 54.37.87.209 gets these:

| Part | URL |
| --- | --- |
| Hub | `https://hub.54-37-87-209.sslip.io:7443` |
| Zitadel, the issuer | `https://id.54-37-87-209.sslip.io` |

The proxy in front of Zitadel, Caddy, fetches the certificates from Let's Encrypt over HTTP-01 on port 80, and renews them. The hub's certificate is issued for the hub's own key, so its pin doesn't change, and the hub reads the renewed file by itself. sslip.io isn't on the Public Suffix List, so its names share Let's Encrypt's limit of new certificates per domain with everyone else who uses it. sslip.io has a raised limit, but a domain of your own is safer:

```bash
rookery server install root@54.37.87.209 --domain cloud.example.com --admin-email ada@example.com
```

That needs two DNS records, both pointing at the edge: `hub.cloud.example.com A 54.37.87.209` and `id.cloud.example.com A 54.37.87.209`. The hub's record must be DNS only, since a proxy such as Cloudflare's carries neither UDP 7443 nor WebTransport. The identity provider's may sit behind Cloudflare's proxy, because the certificate comes over HTTP-01 only. Set Cloudflare's SSL mode to Full (strict), and don't redirect `/.well-known/acme-challenge/` on port 80. On the server itself both names point at its edge address in `/etc/hosts`, so the hub's token checks and the install's calls to Zitadel stay on the machine.

On the edge, everyone signs in.

When the hub section of `server.json` names a `webDir`, the hub serves that client web build at its URL, such as Crow's, which signs in through Zitadel and shows the console. Programs can call facets over HTTP at `POST /sparrow/call/<facet>/<method>` with a bearer token, and programs that sign in with a key can ask to become nodes: `sparrow node run` with the hub's `sparrow://node` link, adopted by an admin or let in by an enrollment token an admin minted. The hub section of `server.json` turns these off with `"gateway": false` and `"enroll": false`, and `bootstrap.keys` lists key fingerprints of administrators who sign in with a key instead of the bootstrap credential.

| Set-up | Flags | Certificates |
| --- | --- | --- |
| Public, the default | none, or `--domain` | Let's Encrypt |
| Another tunnel, such as Tailscale | `--edge-address 100.101.102.103 --domain D` | Rookery's CA, since Let's Encrypt can't reach the address. Clients trust `/etc/rookery/ca.pem` |
| Behind a relay host | `--relay` with the relay link, `--domain D` | Let's Encrypt, through the relay |
| Private, such as a LAN or Tailscale address | `--private --edge-address IP` | Rookery's CA |

Running the install again with other edge flags switches the server over. Zitadel takes a new name on its existing instance, with its users, so people sign in again and keep their accounts. Tokens from the old name stop working.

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

## The Sparrow desktop app {#the_sparrow_desktop_app}

The install's result and `rookery server status` show a link for the desktop app:

```text
sparrow://connect?auth=oidc&name=hub.cloud.example.com&url=https%3A%2F%2Fhub.cloud.example.com%3A7443
```

Open it, or paste it into the app's connect dialog. The app reads the hub's sign-in from the hub, and signs in at Zitadel with a loopback redirect on any free port. With an edge on Rookery's CA, the computer must trust `/etc/rookery/ca.pem` first.

## The server as a nest {#the_server_as_a_nest}

On one big machine, the server can make machines itself. Add `--nest` to the install, the first time or on a server that runs already:

```bash
rookery server install root@203.0.113.10 --admin-email you@example.com --nest
```

The install adds the server as the `nest` host named after its host name, on the local socket, with the features `incus/server` and `docker/engine`. It writes `/etc/rookery/host.json` and starts `rookeryd`, which links to the hub as any host does. Then it applies the profile once and waits for the apply. An Incus that is set up already keeps its storage pools, networks and instances, and Docker is not restarted, so Postgres, Zitadel and the proxy keep running. Machines made here link to the hub as any host does. Change the nest's profile later with `rookery profile set` and `rookery apply`, as for any nest.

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

`status` shows each part of the server. That is the units and the containers, the hub with its address and pin, the edge with its certificate and the desktop link, and `rookery serve` with its version and the hub document's revision. The identity provider follows. `--json` prints the same as JSON. `doctor` checks the same and prints, for each problem, the command that fixes it. Both need root or the `rookery` account.

## The units {#the_units}

| Unit | Runs |
| --- | --- |
| `rookery-hub.service` | `rookery hub --config /etc/rookery/server.json`, as `rookery` |
| `rookery-serve.service` | `rookery serve --config /etc/rookery/server.json`, as `rookery` |
| `rookery-firewall.service` | Loads the firewall at boot |
| `rookeryd.service` | On a server that is a nest: the server's own host |

The containers are `rookery-postgres` (Zitadel's database), `rookery-zitadel`, `rookery-login` and `rookery-proxy`, on the Docker network `rookery`. Without Zitadel only the proxy can run, and only for Let's Encrypt. Their logs are `docker logs NAME`, and the units' logs are `journalctl -u UNIT`.

To restart one, `sudo systemctl restart rookery-serve`. Hosts and their terminals keep running while `rookery serve` restarts, since data paths go through the hub only.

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

Accept a newer release of the plugin first, or run `rookery server upgrade --force` to go ahead anyway. `rookery server status` and the console show the newest release's blockers before anyone asks for the upgrade. Built-in plugins follow the program, so they never block one. An upgrade on the server as root, without the hub, can't read the installed plugins and doesn't check them.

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

On a machine that has only Docker, such as a laptop with Docker Desktop, the server runs as one container:

```bash
rookery server install --docker ~/rookery --local-host --domain localhost
```

The folder holds the Compose project. Its one long-running service, `rookery`, runs the image `ghcr.io/aiviarium/rookery`, and `rookery server run` in it runs the hub, `rookery serve` and the sign-in, starting a part again when it stops. The configuration is in the volume `etc` and the state in the volume `state`, so a recreated container keeps the server. With `--local-host` a second container, `host`, is a nest of the server with the feature `docker/engine`, so that you can make a machine straight away.

No container gets the machine's Docker socket. An upgrade, from `rookery server upgrade` or the server's own auto-upgrade, keeps the release's programs in the `state` volume and restarts the parts on them, as on a systemd server, and returns to the previous ones when the server doesn't come up healthy. To move the project's image too:

```bash
rookery server upgrade --docker ~/rookery --image
```

| Command | Does |
| --- | --- |
| `rookery server status --docker ~/rookery` | The containers, the parts `rookery server run` keeps, the image's version and the version that runs, the endpoints and the desktop link |
| `rookery server backup --docker ~/rookery` | The same archive as any other server's |
| `rookery server uninstall --docker ~/rookery` | Removes the containers and keeps the volumes and the folder; `--purge` removes those too, after asking |

## The web build {#the_web_build}

The hub serves a client's web build at its address, for people who open the hub in a browser. Rookery has none of its own: it keeps the build of whichever client you give it, in versions, and switches between them in one step. Everything is a call of `rookery.web`, so an admin does it from any machine, with no shell on the server.

A build is a `tar.gz` archive with an `index.html` at its top, or in the one folder that holds everything. The archive holds only files and folders: a link, a device or a name that leaves the build refuses it. It may be up to 256 MiB, unpack to 1 GiB, and hold 50,000 files.

There are two ways to put a build on the hub. Each unpacks the archive as a version of its own under `/var/lib/rookery/hub/web/versions`, and then switches the hub to it. The hub follows the switch at its next request, with no restart.

**From a web source.** The source is the address of the archive, and its checksum. It works as a plugin source does: you check it, review what it fetched, and accept that.

```bash
rookery web source set https://example.com/build/web.tar.gz
rookery web check
rookery web accept DIGEST
```

`web check` fetches the archive and keeps it as the candidate, and serves nothing. It shows the candidate's digest and whether it matched the source's checksum. The checksum is `--sha256 HEX` on `web source set`, or a file at `--sha256-url`, or when neither is given the archive's address with `.sha256` added, if there is a file there. It is either the bare hex or a line of `sha256sum`'s output. A fetch that does not match is refused and not kept. Without a checksum the candidate says it is not verified. An address with `http` needs a checksum, unless it is on this machine.

`web accept DIGEST` unpacks the candidate with that digest. It refuses if the candidate changed since you looked. `web accept --yes` accepts the candidate there is. To update later, run `web check` again and accept what it finds. `Web.check` and `Web.accept` are the same calls for the console.

**From an upload.** For a build made on your own machine, in a pipeline for example:

```bash
rookery web upload web.tar.gz --sha256 HEX
```

The upload is the acceptance, so it switches at once. `--sha256` is optional and checked when the archive has arrived. A file name of `-` reads standard input.

The server keeps the current version and the four before it. `rookery web status` lists them, and `rookery web use VERSION` switches back to one.

`webDir` in the hub section of `server.json` still works: when it is set, the hub serves that folder, `web status` says so, and the versions are kept but not served. Remove it to serve the versions.

A server installed by an earlier release has no folder of builds yet. An upgrade to this release, or `rookery server install`, makes it and lets `rookery-serve` write it.

The calls are `Web.status`, `Web.setSource`, `Web.removeSource`, `Web.check`, `Web.accept`, `Web.upload` and `Web.use`. All but `Web.status` need admin.

## The state file {#the_state_file}

`rookery serve` keeps hosts, profiles, hub links and grants, jobs, secrets, access, the audit log and the plugins' records in one SQLite file, `/var/lib/rookery/serve/rookery.db`, readable by the `rookery` account only. Two servers cannot open one file at once: the second fails at start and says so. Secrets in it are sealed with the key in `secretKeyFile`.

`rookery serve` no longer runs the platform's parts: settings, documents, issues, messages, spaces and people. These `server.json` fields are ignored, and the log warns when they are set: `databaseUrlFile`, `hooks`, `settings` and `zitadel`. `rookery user` says the server does not serve people.
