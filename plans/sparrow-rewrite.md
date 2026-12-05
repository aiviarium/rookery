# Rookery on Sparrow and Nebula

Rookery is written in Go and speaks only Sparrow. It is a node of a Sparrow hub and administers that hub through `sparrow.hub.admin`. Nebula is the network, and Rookery is its certificate authority. Rookery ships no UI. Its console is Crow's Rookery integration, which draws it for every `rookery.console` facet it finds. The platform (store, data, documents, jobs and the other facilities) is part of Rookery, as a semi-detached module. The Rust system it replaced is at the local tag `rust-final`.

## Guidance for everyone working on this

Whatever you build, keep it **extensible**, **fast** and **good to develop with**:

- **Extensible:** new kinds of hosts, provisioners, plugins and callers fit in without changing what exists. Interfaces come before implementations, and nothing is hard-wired that a contract could describe.
- **Fast:** at run time, and in builds, tests and CI. A slow path, a slow test or a slow build is a bug to fix, not something to live with.
- **Good to develop with:** the code is easy to read, easy to run locally and easy to debug. Errors say what to do next, and a new contributor gets from clone to a passing test in minutes.

When two of these pull against each other, say so in the PR and choose deliberately.

## 1. Decisions and rules

The owner decided these:

1. Go, as the other Sparrow systems are.
2. Sparrow for every call and transport. No JSON-RPC, no `/ws`, no `/rpc`, no HTTP API of rookeryd.
3. Rookery maintains its hub and administers it.
4. Nebula, managed by the Rookery server, in place of Tailscale.
5. No shell of its own.
6. API first. Every capability is a facet, for any caller. The CLI and Crow's console are consumers like any other.
7. The platform is Rookery's, semi-detached. Rookery's parts and other applications depend on Rookery's contracts.
8. Zitadel is the default identity provider; any OIDC provider works.
9. No migration and no compatibility layers.
10. Setting up is one CLI command, over SSH or on the machine itself, safe to run again.

Every part is judged by these rules:

- **One Sparrow node per machine.** Nothing else opens a node. A facet's name shows where it comes from: the machine's node, then what's inside it.
- **Facets are logical**, and many of them must be cheap (section 13).
- **Sparrow is the one mechanism for typing, addressing and calling.** No parallel type systems, argument parsers, ad-hoc RPC shapes or registries.
- **Code over config.** One small manifest per plugin; everything else is typed code. Files on disk only for what must exist before any process can reach anything.
- **Setup is local.** Setup calls are ordinary calls on their own machine, never through the hub.
- **Sparrow stays generic.** Rookery's plumbing stays in Rookery.
- **Remove what nothing uses**, and keep designs simple.
- **Testable:** most behaviour is tested in one process with fakes, and CI is fast.

## 2. The shape

```text
                         Nebula mesh (UDP, one gated port per machine)
 ┌──────────────┐      ┌────────────────────────────────────────────────────┐
 │ maintainer   │      │ control host                                       │
 │ rookery CLI  │─────▶│ rookery hub ◀── dial-in ── rookery serve           │
 │ desktop app  │      │ (overlay IP)                 domain + platform     │
 └──────┬───────┘      │                              extension host (Bun)  │
        │ OIDC sign-in │ Zitadel ── Postgres ── nebula, lighthouse          │
        └─────────────▶│                                                    │
                       └─────────────────────────▲──────────────────────────┘
                                                 │ dial-in
               ┌─────────────────────────────────┼──────────────┐
               │ host                            │              │
               │ nebula ── rookeryd (node host.<id>) ◀── box    │
               └────────────────────────────────────────────────┘
```

| Process | Where | Sparrow role | Notes |
| --- | --- | --- | --- |
| `rookery hub` | Control host | Hub | Listens on its overlay IP and on the client edge. Rookery deploys it |
| `rookery serve` | Control host | Node `rookery`, the hub's controller | Domain and platform in one process on one Postgres. Holds the online CA |
| Extension host | Child of `rookery serve`, on Bun | Peer over the pipe binding | Runs plugins' server code, one worker per plugin |
| Zitadel | Control host, containers | none | Its own database in the same Postgres |
| `rookeryd` | Every host, as root | Node `host.<id>` | Dials in |
| `box` | On a host | Client of rookeryd over a Unix socket | Never reaches the hub |
| `rookery` | A person's machine | Client | OIDC sign-in, on the client edge; the mesh for tunnels |
| `rookery mesh daemon` | Machines with system Nebula | none | rookeryd writes its config and renews its certificate |

One `rookery` binary holds all of these but Postgres and Zitadel, each run from its own systemd unit; the extension host is an embedded Bun bundle. The hub is its own process so a Rookery crash or upgrade doesn't drop sessions. The platform runs inside `rookery serve` and the domain calls it through Go interfaces; everyone else calls its facets, so it could move to a node of its own later.

## 3. Nodes, facets and calls

Node IDs are stable and match `[a-z0-9-]+(\.[a-z0-9-]+)*`. Host names change; host ids don't. Facet names use dots throughout.

| Node | Facets |
| --- | --- |
| `rookery` | Domain: `rookery.hosts`, `.profiles`, `.provisioners`, `.machines`, `.mesh`, `.plugins`, `.access`, `.release`, `.console` |
| `rookery` | Platform: `rookery.data`, `.spaces`, `.entities`, `.documents`, `.connections`, `.storage`, `.settings`, `.secrets`, `.blobs`, `.jobs`, `.topics`, `.events`, `.notify`, `.schedules`, `.audit`, `.users` |
| `rookery` | Plugins: `rookery.p.<plugin>` and below (section 10). On the local socket only: `rookery.local` |
| `host.<id>` (32 hex digits) | `host.<id>` (`rookery.host@1`); `host.<id>.f.<plugin>.<feature>` per applied feature (`rookery.feature@1`); `host.<id>.prov.<plugin>.<type>` per offered provisioner (`rookery.provisioner@1`) |

There are no other nodes. The module and the CLI show host names from `rookery.hosts`, mapped by `implements` and a `rookery.host.id` annotation.

- **Control** (apply, provision, profiles, roll-outs): client → hub → `rookery`, which calls `host.<id>` as `node:rookery` with the caller's context, so the hub checks both.
- **Data paths** (terminals, files, logs, port forwards, feature actions): client → hub → `host.<id>`. A Rookery restart doesn't drop them. Rookery decides who may through the grants it writes.
- **Platform:** applications and plugins call the platform facets with their own principal or the user's context.

## 4. Contracts and code

Interfaces live in `interfaces/` (IDL, `conform`, generator, test vectors, `gen-check`) and are published in the hub document's `interfaces`.

| Interface | Covers |
| --- | --- |
| `rookery.host@1` | Status, power, update, sessions, files, units, logs, processes, network (dial, connect, listeners), apply, mesh |
| `rookery.feature@1` | `state` (applied config, units, plugin version, last apply) and the feature's actions |
| `rookery.provisioner@1` | Typed create methods per machine kind, destroy, status, endpoints |
| Domain and platform facets | One interface each |
| `rookery.local`, `rookery.ext@1`, `rookery.exthost@1` | Internal |

Rules: no assumed client (no prompts, redirects or "open this link"); identity comes from the call, never a parameter; long work is a job, followed with `rookery.jobs.watch`; errors are Sparrow status codes with `ErrorDetail`; UI-only aggregates live in `rookery.console` and nothing else depends on them; the CLI uses no private surface. `conform.AssertImplements` fails when a bound facet declares a method that has no handler.

How the code fits together:

- The TypeScript types of the SDK and the console (`sdk/src/generated.ts`, `api/src/index.ts`, published as `@rookery/api`) are generated from `interfaces/` by the emitter in `interfaces/internal/gen`. The worker protocol carries the `rookery.ext@1` and `rookery.exthost@1` calls. Crow's console checks its fake against them.
- `serve.Options` takes one explicit module list, `serve.Modules()`. `wiring.ServeOptions` builds the options the same way for main, webdev and the tests in `cmd`. Webdev runs the real `pluginsfacet` on `platformfake`.
- One `api.Actor` with groups is the caller everywhere. One `sval` package, in `interfaces/conform`, converts Sparrow values. One hub dialer, `hubclient.Dial`. Role levels are one table, `hubctl.BuiltinGrants`. The local facets are built once.
- Host status is a plain loop in `lead()`.

## 5. The platform

| Part | What it is |
| --- | --- |
| Store | Postgres only, pgx, numbered migrations. Schema `rookery`; plugins' collections in `p_<plugin>` |
| Data | Collections, the structured filter (`FILTER.md`), live queries and the change feed as Sparrow streams, entities, references, history, search |
| Jobs | Jobs, leases, durable topics, at-most-once events, notify, schedules, webhooks |
| Facilities | Settings, storage with revisions, secrets, blobs, connections, grants, audit, users and groups |
| Documents | Go keeps tables, versions, indexes and permissions. The live Yjs replica and its sync stream run in the extension host, since Go has no Yjs |

These are Rookery's product platform. Plugins declare their use of them in the stored definition, as Sparrow types (section 10): `settings`, `connections`, `schedules` and `data` each `Declare` from it, and a value is checked by encoding it with its struct (`plugindef.CheckStruct`). Webhooks arrive on a small `/hooks` listener, on only when the server config names an address: the one exception to "no public port".

### Behaviour that binds

- **Leader lock.** One server per database leads, holding a session-level Postgres advisory lock on its own connection outside the pool. It checks that connection every second; a check over 3 s counts as lost, and the leader steps down. Only the leader holds the hub link, runs jobs and runs the leader's loops. A standby never dials in while the leader runs, since a node that dials in again replaces the old session.
- **Standby takeover, in order:** take the lock; write what lives in local files from the database and blob store (the extension host's state; plugin folders are in section 18); then dial in as `node:rookery` and start the job worker, which first fails the attempts the old leader left running; then resume the loops (hub watch, mesh pushes, host status).
- **One attempt per apply.** Applies, roll-outs and provisioning run with one attempt. An attempt a stopped leader left running fails as `job.interrupted` and is not rerun by itself; a person decides. Other kinds retry with a doubling wait unless the error is permanent.
- **Record grants with inheritance.** `view`, `use` and `manage` on any resource, inherited through parents (up to 16 levels). The hub gates the facet; the platform checks the record against the call's acting principal.
- **Sealing with a key id.** AES-256-GCM under a key in a file outside the database: `/var/lib/rookery/secrets/seal.key`, made by the install and named by the server config's `secretKeyFile`. Each value names its key by a short id, so a rekey can tell old from new, and binds its row (a secret's namespace, owner and name; a rename seals it again) as associated data, so a value copied to another row does not open.

### Storage and secrets

Rookery's own values live in `Storage` like anyone's: the mesh's CA certificates are `mesh.cas` in namespace `rookery`; profiles, plugin sources and provisioners have namespaces `rookery.profiles`, `rookery.plugins` and `rookery.provisioners`. Stored values are structured (integers, floats, times, bytes, UUIDs, lists and maps, as Sparrow values are), never JSON text: `rookery/internal/stored` keeps a Go record as a map by its fields' JSON names, each field with its type, so a profile's arguments read back as they were written.

`api.Secrets` is one facility and one sealed table, `rookery.secrets`, keyed by namespace, owner (`""` for the namespace's own, a person's principal for theirs) and name. The facet `rookery.secrets` serves it with its access rules; Rookery's own secrets (the online CA's key `mesh.online-ca-key`, resource bindings) are in namespace `rookery`, provisioners' in `provisioner:<hex>`. The facet refuses namespace `rookery` to every caller, administrators included; Rookery's code reads those secrets through `api.Secrets` alone.

## 6. Nebula

### CAs and certificates

Nebula has no intermediate CAs, so every host trusts two roots:

| CA | Key | Signs |
| --- | --- | --- |
| Online | Sealed in Postgres. The install makes it as a file; `rookery serve` imports it on first start and deletes the file | `host`, `nest`, `machine`, `user` |
| Offline | The owner's machine or a hardware key | `hub`, `rookery`, `lighthouse`, `ops` |

- The CAs are restricted by group, not network (Nebula compares prefix lengths, so both need the whole range). Firewall rules match both `group` and `ca_name`, so a `hub` certificate from the online CA matches nothing. A leaked online key gives host-level identities only; Sparrow's credentials, pins and grants still guard everything above the network.
- `--single` puts both in one CA on the server, for a lab.
- The offline CA signs the control host's certificate for a year; renewing it means running the install over SSH again.
- Host certificates last 7 days and renew at half-life; user certificates 30 days. The online CA lasts a year.
- **Renewal:** rookeryd checks every minute, makes its own key pair and sends only the public key to `rookery.mesh.renew`. Rookery fills in address and groups from its records and limits the rate.
- **Revocation:** short lifetimes, and a blocklist pushed to every rookeryd, which Nebula reloads on SIGHUP. A host offline past expiry falls off the mesh and is re-enrolled.

### Addresses, names, groups

- Addresses come from `10.42.0.0/16` by default, set at install; infrastructure gets `10.42.0.0/24`. The allocation is a Postgres table.
- On the mesh the hub is `hub.mesh.internal`, Zitadel (with `--private`) `id.mesh.internal`. Rookery hands these names out with the mesh config; embedded Nebula resolves them itself, system Nebula and rookeryd write `/etc/hosts`. The lighthouse's DNS serves host names.
- A small X.509 CA, apart from the Nebula CAs, signs the hub's certificate for `hub.mesh.internal`, and Zitadel's and the edge's names when Let's Encrypt can't reach the edge. It is constrained to `mesh.internal` and those names, and made again when the names leave it. The hub's key stays, and with it the pin that hosts, `rookery serve` and the CLI check.

**The client edge.** People reach the hub and Zitadel without Nebula, on an edge address: the server's public address by default, another tunnel's (`--edge-address`, such as Tailscale's), or the control host's overlay address behind a relay host (`--relay`). `--private` has no edge. The names are `hub.D` and `id.D` for `--domain D`, set one by one with `--hub-name` and `--identity-name`, else `hub.ADDRESS.sslip.io` and `id.ADDRESS.sslip.io`, which need no DNS work but share Let's Encrypt's limits for `sslip.io`. On a public edge (and through a relay) the proxy, Caddy, fetches Let's Encrypt certificates over HTTP-01 only, so the identity name may sit behind Cloudflare's proxy; the hub's name must be DNS only, since that proxy carries neither UDP nor WebTransport. Caddy keeps the hub's name with `reuse_private_keys` and the hub's own key put in its storage first, so the hub serves Let's Encrypt's certificate for that name with an unchanged pin, reading the file again when it renews. Any other edge gets Rookery's CA's certificates. On the control host the edge's names point at its overlay address in `/etc/hosts`, so the hub's introspection and the install's Zitadel calls stay on the machine with the public host name. The Web Profile advertises the edge's endpoints; hosts and joining machines get the mesh's. Anonymous sessions (joining with an invite) are taken only on loopback and the mesh's listener, never on the edge's or from a relay. Zitadel takes a changed identity name on its existing instance: its setup adds the new external domain (`config_change`), so a rerun of the install with other names switches the server over. The install and `rookery server status` print a `sparrow://connect` link with the hub's edge URL and the web root's key; the desktop app picks a free loopback port for its redirect, which Zitadel takes for a native app on any port.
- Groups are by role, never by person. Rookery writes each host's inbound firewall:

| From | To | Port |
| --- | --- | --- |
| `host`, `nest`, `machine`, `rookery`, `user`, `ops` | `hub` | The hub's port, UDP and TCP |
| `user`, `ops` | `hub` (Zitadel) | 443 |
| A relay host, by its overlay address | `hub` (the proxy) | 80, 443 |
| `ops` | Every host | 22 |
| `nest` | Its own machines | What the provisioners need |
| Everyone | `lighthouse` | Nebula, DNS |

- Rookery pushes config with `Mesh.configure` and a revert window; rookeryd reverts unless `Mesh.confirm` comes in time, which it takes only after reaching the hub afresh over the new config (section 16).

### Lighthouse, containers, MTU

- The control host is the first lighthouse and relay, and also holds the online CA. That risk is accepted and documented for a single-box install.
- Incus instances get a `rookery-nebula` profile with `/dev/net/tun` and run Nebula with their own identity. Docker containers inside an Incus instance use the instance's Nebula.
- Rookery writes `tun.mtu` 1300 and refuses anything below 1280. Sparrow's WebTransport starts with 1252-byte packets so QUIC's first packet fits.

### People's machines

`rookery mesh join INVITE` makes a key pair, gets a `user` certificate and signs in. The invite comes from `rookery mesh invite` and lasts a day; its certificate names no person, and the first renewal after sign-in claims the machine. The CLI and the desktop app embed Nebula in user space (the `service` package on gVisor's netstack), so they need no TUN, root or daemon. Rookery carries a small fork of `service` with `ListenUDP`. For a browser, sign-in runs a SOCKS5 proxy onto the mesh, and `rookery mesh proxy` keeps one running. `--system` runs system Nebula instead.

## 7. Identity and access

- The install deploys Zitadel and sets it up through its management API: organisation, admin, a project with roles, a PKCE app for the CLI, desktop app and module, an API app for the hub, and an action that writes the project's roles as a flat `groups` claim. Running it again changes nothing.
- The hub checks tokens with the Zitadel project ID as audience and introspection with the API app's client secret, reading roles of that project only.
- `rookery login --device` uses the device grant. `--oidc-issuer URL --oidc-client ID` uses another provider; only the setup step is Zitadel's.
- Service accounts and personal access tokens come from the provider. Rookery mints no tokens for people.
- People are managed through a small identity-provider interface (`api.IdentityProvider`), with Zitadel's as its one implementation: `rookery.users` Directory lists the accounts, invites (with a one-time link, or Zitadel's mail), deactivates, reactivates, removes and starts password resets, for admins; `rookery user ...` and the console's People call it. `rookery serve` calls Zitadel as the machine user `rookery-users`, which holds only `ORG_USER_MANAGER`; the install makes it and its key. Invited people get the role `member` and Rookery groups. With `--oidc-issuer` there is no implementation, and the console says so.
- The hub passes on only a caller's principal and groups, and Zitadel's JWT access tokens carry no profile claims, so a person's name, login and email address come from the provider's account, read the first time they are seen and whenever an admin lists the accounts.

| Who | Principal | Authenticated by |
| --- | --- | --- |
| A person or service account | `user:<sub>` | An OIDC access token at the hub |
| Rookery | `node:rookery` | A link credential made at install |
| A host | `node:host.<id>` | A link credential made at enrolment, with the hub's URL and pin |
| The agent on a host | none at the hub | Peer credentials on rookeryd's socket |
| A plugin's server code | `node:rookery`, with the user's context | The plugin's permissions and a per-call token, checked by Rookery |

Nebula decides who can reach whom; Sparrow decides who is who and who may call what. Rookery never maps overlay addresses to principals.

**Grants.** Users are rows per issuer and subject, made at first sign-in. Grants on hosts are compiled into the hub document's `grants`, such as `[user:alice@<issuer>, host.<id>.*, use]` and `[group:ops@<issuer>, host.*, manage]`; people are `user:<subject>@<issuer ID>` and their groups `group:<role>@<issuer ID>`. Methods carry `sparrow.level`: `manage` for root, `use` for the agent. The hub forwards a call's groups to nodes (metadata key 38), so rookeryd and Rookery give the local, admin and ops groups their levels. Members get `use` on `rookery.hosts` and are checked per host. Triggers on grants, owners and parents push a change to the hub at once instead of on the 30 s resync. Records are checked in Rookery (section 5). Uninstalling a plugin removes the grants on its facets.

## 8. Hosts and rookeryd

Host types are `managed`, `nest` and `workstation`. A nest is the host where machines are made. The type was called `node` until the owner renamed it, because "node" collided with Sparrow's node, which every host is.

- rookeryd keeps processes in memory; they end when it restarts. Terminals live in each account's terminal holder and outlive it (`plans/terminals-and-agents.md`). Files act as the agent through per-thread file-system credentials; the methods ending in `As`, at manage, act as root (no switch, anywhere under `/`) or another account of the host, with that account's roots. `Processes` and `Network` serve the console and other callers.
- Built-in operations are typed methods of `rookery.host@1`: `Host.status`, `Host.update` (apt upgrade as root, returned as a `Session` the caller follows), `Host.power` (which covers reboot).
- Files on the host: `host.json` (`id`, `name`, `hub`, `pin`), the credential and the mesh files. Nothing else is configuration.
- **rookeryd's own state** is `/var/lib/rookeryd/record.json`: the agent and operator accounts (`agent` until a workstation's apply names them, or the `--agent` of `host join`), the last apply, the last one that succeeded, and its type and features (each feature's definition, the plugin's version and its config without secrets). rookeryd writes it from the request and the run's result, and hands the role its own facts in `local.json` beside the bundle's vars. The agent's home is the root for files.
- A feature's secrets are config fields marked `rookery.ui.secret`, delivered with the apply. Code that runs on hosts beyond features gets designed when a real case arrives.
- **Updating rookeryd (decided 2026-11-30).** Every host, machines included, runs the server's own build, updated from the client and never over SSH. `rookery.release@1` (facet `rookery.release`, granted `use` to each host's node) offers serve's own executable for its system and any `rookery-<os>-<arch>` in `/usr/lib/rookery/release`, by SHA-256, and streams one with `Release.download`. `Host.updateRookeryd` has rookeryd fetch it, check its size and SHA-256 and that it runs (`rookery version`), rename it over its own program and restart through `systemctl --no-block restart rookeryd.service` after answering. The trust is the hub pin in `host.json` and Sparrow's naming rule: only node `rookery` may publish `rookery.*`, so the program is what serve offers, as an apply's bundle is. `Host.status` reports `build` (the program's SHA-256), so builds of one version, `dev` included, tell apart. The leader reads each host's rookeryd as it links (and every 10 minutes) and shows `version`, `build` and `behind` in `HostInfo`; unless `Release.setAutoUpdate(false)` (stored in Rookery's storage, `rookery host auto-update off`), it queues a `hosts.updateRookeryd` job for a host that is behind, once per build it runs. `Actions.updateRookeryd` (`rookery host update HOST...|--all`, the console's Update and Update all) runs the same job, 4 hosts at a time, and waits until each is back on the new build. A host whose rookeryd predates the method gets the program through `Sessions.openPrivileged` and `Sessions.attach` into a root shell that checks the SHA-256 and does the same. apt's upgrade moved to `rookery host upgrade`.
- **Older hosts keep linking (decided 2026-11-30).** The hub refuses a facet whose `implements` names a document it does not hold (core 10.3), so an additive change to `rookery.host@1` would lock out every older rookeryd. The generator keeps the earlier documents of the interfaces hosts implement (`rookery.host`, `.feature`, `.provisioner`) in `interfaces/vectors/previous.cbor`, only those that are compatible predecessors of the current one, and Rookery adds them to the hub document's `interfaces`. Rookery matches them with `Def.Claims`. Methods an older host lacks fail as unknown methods do. No Sparrow change.
- **A machine's name is its host's.** A machine record keeps the name it was made with, which is the engine's; with a host, `rookery.machines` shows the host's current name. Ids tie them.
- `rookery.hosts@1` has `Hosts.remove`, `update` and `watch`. `Hosts.remove` is a job; with `destroyMachine` a provisioned host goes with its machine, without it the machine stays and loses its host.

**Enrolment.** Every route ends in `rookery host join`, which installs Nebula with a certificate and rookeryd with its credential and the hub's URL and pin. Rookery then registers `host.<id>` in the hub's document.

| Route | First contact |
| --- | --- |
| Incus or Docker machine | The nest's rookeryd pushes its binary and an invite through the engine's API (section 11). No SSH |
| Existing server | `rookery host add NAME [USER@]ADDRESS`: its SSH key, or a password or key used once, with the host key recorded. It runs `host join` over SSH with the invite on stdin, using `sudo -n` for a non-root user, who becomes the agent account. The invite lasts an hour, once. The console does the same from the server (`Hosts.sshKey`, `probe`, `add`): serve's own key in its state directory (`ssh/id_ed25519`, its public half shown to paste into `authorized_keys`), or a password typed once, held in serve's memory until the `hosts.add` job takes it and never in the job's parameters, its log or a command line. The host key is shown first and must be confirmed; serve records it in `ssh/known_hosts` and refuses a changed one. A host that does not join is removed again |
| Behind NAT, a laptop | `curl … \| sh -s -- host INVITE`. Needs only outbound UDP to the lighthouse |
| Cloud machine | A cloud-init seed from `rookery machine seed`, with an invite valid 24 hours |
| Bare metal | The installer media (section 15) |

**Remote desktop (decided 2026-11-30).** RDP with xrdp and its Xorg back end, from Ubuntu's packages, as the feature `workstation/remote-desktop`: each login as the agent gets its own XFCE session (with its own D-Bus session, apart from the shared desktop's), which stays when the client leaves; clipboard, resize and sound (pipewire-module-xrdp) come with xrdp. It wins on least code that is usable now: every system has a good native client (mstsc, Windows App, FreeRDP and Remmina), and nothing new is needed on the wire beyond a TCP forward. The traffic goes over the hub as byte streams, never the mesh:
- A feature declares the loopback ports its services listen on (`ports` in its definition: port, name, label, protocol). `Network.connect` (use) reaches only those, and `Network.ports` lists them; the hub lets it through for those with `use` on the host. xrdp listens on 127.0.0.1:3389 only.
- The password is made on the host by the apply, kept in the agent's `~/.config/rookery/remote-desktop` and checked through pam_pwdfile against a hash only root reads, so the agent's account keeps no password. Clients read it with `Files.read`, which acts as the agent.
- Clients: `rookery desktop HOST` opens a local port and starts the system's RDP client on it; `rookery forward HOST PORT` forwards any declared port. The console's Remote desktop tab draws the shared desktop of `workstation/desktop` itself, in any Sparrow shell: noVNC's RFB client in the module, on a `Network.connect` call in the module's own session (no local port, no native client, no shell facet), with fit, remote resize, clipboard, Ctrl+Alt+Del, reconnect and a full-window mode (`sparrow.flow@1` with `size: "full"`). For RDP it shows the username and the `rookery desktop` command.
- `workstation/desktop` declares its VNC (5901) and noVNC (6080) ports, so the shared agent desktop opens in a browser through the same forward.
- Later, if wanted: an in-browser RDP viewer (Guacamole or IronRDP's web client) for the console outside the desktop app; GNOME Remote Desktop's headless sessions, or xrdp 0.10's H.264 (GFX), once Ubuntu ships it; Selkies (WebRTC) for GPU workloads.

## 9. Applying and features

Ansible runs on the host. Rookery builds a bundle (a tar.gz with the role, the profile's plugins and the variables) and streams it to `Apply.apply`. rookeryd unpacks it privately, runs `ansible-playbook -c local` (installing ansible-core with apt if missing), and streams the output back as the job's log. The role lives in `rookery/provision/ansible`, embedded in the binary.

- **Profiles** are stored as numbered revisions; a host without one has revision 0, from its type. A profile is a list of feature instances, each a value of its feature's config type.
- **Roll-outs** apply at most 4 hosts at a time, each as a child `hosts.apply` job.

### Features

- A feature's config is a Sparrow struct type, with `rookery.ui.*` annotations: `label`, `help`, `default`, `secret`, `choices`, `group` (and `multiline` for long text). The role's own settings are one too: the struct `Settings` of `provision.RoleFacet`, with `rookery.hostTypes` on the settings only workstations take.
- `Apply.apply` carries the profile's features in its order (`AppliedFeature`: plugin, version, the stored `FeatureDefinition`, and the config encoded as a value of the feature's `Config` with every default filled in). The bundle holds the role, the plugins' folders and `vars.json` (type, revision, role settings). rookeryd decodes each config into `rookery_<plugin>_<field>` and writes `rookery_features` into `local.json`: id, plugin, packages, tasks, script, guide and those variables. The role reads only that, never `plugin.json` or the definition.
- After an apply that succeeds rookeryd publishes `host.<id>.f.<plugin>.<feature>` for each feature, implementing `rookery.feature@1` (`Feature.state`: the config without secrets, units, plugin version, the apply). The facet's definition is the interface's plus the feature's own facet document from the plugin (Config, actions in the service `Actions`) with the feature's IDs moved past the interface's (`hostd.ComposeFeature`). It holds nothing of the host, so identical features on many hosts share one definition; the host is only in the name. The facets are those of the last good apply, rebuilt from the record when rookeryd starts.
- **Actions are methods** of the feature facet: input a struct, output a line stream or a byte stream for a terminal, annotations `rookery.confirm`, `rookery.account` and `rookery.extends`; root needs `sparrow.level: manage`. An action runs the feature's script (`/usr/local/lib/rookery/features/<plugin>-<feature>`) as the agent or root with the action's name and then the input's fields, in their order, as arguments (a bool `true`/`false`, a list one item a line, an absent field `""`), stdout and stderr streamed as lines, or on a terminal as bytes; a non-zero exit fails the call with failed_precondition after the output. Because an action is a method of the host's own facet, it reaches the host by the same path as any other call.
- **Dynamic choices** name an action of the same feature whose output lines are the choices (backup's `restore` names `ids`); the console offers them only once the feature is applied, and before that the field is free text, or a static enum from the type.
- **Offers are decided once,** by rookeryd: after an apply that succeeds, for each type a feature's definition offers (declared once, with its label), rookeryd publishes `host.<id>.prov.<plugin>.<type>` when it has an engine for it whose `Check` says ready; an Incus without QEMU offers no VMs, and `incus/vm` can name another Incus with `ROOKERY_INCUS_VM_SOCKET`.
- Access is the host's grants on its facets (`host.<hex>.*`), with each method's level deciding use or manage.
- The console's host actions page lists the host's `f.*` facets and runs their methods with SchemaForm (section 14); `rookery host status` lists each feature's facet and actions, and `rookery run` calls one.

## 10. Plugins

Every plugin in the repository is content for machines: Ansible features, scripted actions, provisioner offers. Server and client code exist only in the test fixture.

### The package

A plugin is a folder `<id>/` with `plugin.json`, `plugin.ts`, tasks, scripts and a guide.

- **`plugin.json`:** `id`, `name`, `version`, `description`, `license`, `requires` (Rookery API range, other plugins), `entry` (`definition`, optionally `server`, `client`), `permissions`. Its JSON Schema is `platform/api/plugindef/plugin.schema.json`; `ParseManifest` checks it, refuses unknown fields and a `requires.rookery` this release is outside of.
- **`permissions`:** `machines:apply`, `data`, `storage`, `jobs`, `webhooks`, `secrets:read`, `hosts:view`, `people:view`, each with plain words the review prints. A definition is checked against them: features need `machines:apply`, collections `data`, webhooks `webhooks`; a webhook's job is `<plugin>.<name>`; a feature's `requires` names features of the plugin or of one in `requires.plugins`. Server code's calls are held to them at run time: each per-call token carries the plugin's permissions, and `platform/facets` answers a facet they don't grant with `permission_denied` (`data`, `storage`, `jobs`, `secrets:read`, `people:view` for listing people, and `hosts:view` for the read-only `rookery.hosts` the pipe serves: list, get, getByName and watch, which the SDK offers as `rk.api.hosts` and `ctx.api.hosts` (`interfaces.PipeViews`); settings, connections, topics, events, notify, audit and `Users.me` are free). `ExtHost.handle` needs `jobs`.
- **`plugin.ts`:** the SDK's `definePlugin`, `feature`, `action`, `collection`, `ui` and `data` builders over `t` emit rookery.plugin@1 `PluginDefinition` (`interfaces/libs.go`): features (label, host types, requires, packages, tasks, script, units, guide, offers with labels, and a Sparrow facet document per feature holding `Config` and the service `Actions`), collections (row types in one facet document, `rookery.data.*` annotations), webhooks, and whether it exports `migrate`. Fields carry `rookery.ui.label`, `help`, `default`, `secret`, `choices`, `group`; actions carry `rookery.ui.label`, `rookery.account`, `rookery.confirm`, `rookery.extends`. Settings (one struct, `rookery.settings.scopes`), connection types (a facet document per type with struct `Config`, `secret` fields as its secrets), schedules, space kinds and a collection's `entity` are in the definition too, installed by `SettingsPart`, `ConnectionsPart`, `SchedulesPart` and `DataPart` from the stored definition.
- Shell lives in script files with subcommands (`scripts/docker.sh status`, `scripts/unity.sh login` and so on). Settings such as the backup repository, retention and paths, and Unity's editor version and modules, are config fields.
- **Typed contributions:** feature config and action inputs are Sparrow types. A profile holds each feature's config as a value of its `Config` by field name, and the role's settings as a value of `provision.RoleFacet()`'s `Settings`; `Check` fills the `rookery.ui.default`s and encodes the value with its type (`plugindef.CheckStruct`), then checks `rookery.ui.choices` and `rookery.hostTypes`. `Profiles.catalogue` carries each feature's facet document and the role's. A plugin setting is a field of the definition's settings struct (key `<plugin>.<field>`), which the console draws with `SchemaForm`.
- The review's digest (SHA-256 of the manifest, the encoded definition and every file of the folder but `plugin.sig`) is what install and accept check, and what an author signs. `plugin.sig` holds the signer's Ed25519 public key (`ed25519:<base64>`) and a signature of the digest (`rookery plugin key new`, `rookery plugin sign DIR --key FILE`). Keys are trusted per source: `Sources.add` takes `keys` and `Sources.trust` replaces them. A source with keys installs only plugins one of them signed (review refuses the rest, and the install and accept jobs check again); a source without keys installs whatever was reviewed. The built-in plugins are trusted as part of the release. The digest covers the evaluated definition, so an author signs with the release the servers run.
- **Built-in plugins** (`backup`, `docker`, `github`, `incus`, `unity`, `host`, `workstation`) live in `rookery/plugins/<id>/`, embedded by the package there, with their definitions evaluated into `rookery/plugins/definitions/<id>.cbor` (`make plugin-definitions`; `make exthost-test` says when they are stale) so a server without Bun has them.

**Sources.** A source is a folder or a git repository, recorded by the commit read (a folder's is the SHA-256 of its files; git is pinned from `git ls-remote`, fetched at depth 1). A newer commit installs only when someone accepts it. Check keeps the newer commit's snapshot, so review reads it at once.

### Install, upgrade, uninstall

- **Install evaluates first.** `Plugins.review` evaluates `plugin.ts` in the sandbox and returns the manifest and the evaluated definition together with their digest; `rookery plugin review`, `plugin install` and the console show it. `Plugins.install` and `Sources.accept` take each plugin's digest, and the job evaluates again and refuses anything else. The platform's plugins store keeps the exact definition with version, source and commit. Profiles, the catalogue, the console and every apply read that stored definition.
- **The sandbox** is one `bun run` of the extension host's `sandbox.js` per call, with no environment, a time cap (10 s) and a memory cap (512 MB), killed when its time is up. Each run is in a bubblewrap jail (`platform/plugins/jail.go`): new user, mount, PID, IPC, UTS and network namespaces, a read-only root of Bun, the sandbox's files, the system libraries and the plugin's folder (after `realpath`) at `/plugin`, a private `/tmp`, and `prlimit` caps on CPU time, file size and descriptors. The jail is best effort: without bwrap, or where it can't make a jail, a run is unjailed and the first one logs a warning. Links that resolve outside the folder are refused before bundling and again for each file the bundle takes in. It bundles `plugin.ts` with only `@rookery/sdk` and the plugin's own files importable, rejects dynamic `import`, `import.meta` and `require`, and runs it in a worker with `fetch`, `WebSocket`, `Function` and the other function constructors, the dangerous members of the `Bun` object (whatever way the bundle reaches `Bun`), `process.getBuiltinModule`, `process.env` and the rest replaced by refusals. Tests in `host/test/sandbox.test.ts` and `platform/plugins/sandbox_test.go` prove that network, files, processes, each bypass of the worker's checks (the Function constructor, a computed `Bun`, `self.Bun`, `process.getBuiltinModule`, a dynamic import built from strings, a link to a host file) and a definition that does not finish fail; `platform/plugins/jail_test.go` proves the jail hides files, network and processes and keeps the folder read-only. The jail's tests skip where bwrap or user namespaces are missing; CI installs bubblewrap and allows them. `rookery plugin check DIR` runs the same locally.
- **Upgrades:** before a newer commit is accepted, every profile listing a feature of an updated plugin is checked against the new definition. Values that no longer fit are carried over by the plugin's `migrate` (run in the sandbox) into a new profile revision by `plugin:<id>`; without one the review says why and accept is refused. Collections change by code: `plugin.ts` exports `migrateData(tx, from)`, which an upgrade runs in the extension host before the new collections apply, with the version it upgrades from. Its steps (`renameField`, `dropField`, `renameCollection`, `dropCollection`, `purgeTrash`) go through `ExtHost.alter`, allowed only on a migrating token; rows through the plugin's data facet. A change the new definition can't apply by adding is refused unless a step made it.
- **Uninstall** is refused while a profile lists one of its features. It removes grants, the record, the parts' collections and webhooks, and fails its waiting jobs.
- One record per installed plugin in `rookery.plugins`, the stored definition; a built-in plugin has a record only while it is turned off. `facet.Deps` has `PluginRecords` (always wired) and `PluginRuntime` (evaluate, migrate, install, needs Bun).

### Server and client code

- Server code runs in the extension host, one worker per plugin in one process. Setup calls are local, over the extension host's pipe. Per-call tokens enforce permissions; they guard the API, not memory.
- `rk.facet(name, builder)` with typed methods and `sparrow.level` is a plugin's API. Rookery publishes it under `rookery.p.<plugin>` through `platform/plugins/relay.go`, which accepts only names under the plugin's prefix. One plugin calls another through its facet, acting for the person.
- `rk.jobs.handle(kind, options, fn)` registers a job kind at runtime through `ExtHost.handle`, only under `<plugin>.*`. A job nobody handles waits.
- Webhooks and schedules are in the definition, so they queue jobs while the plugin is down.
- The SDK calls the platform facets directly, with Sparrow status codes for errors.
- Client code is a web module `rookery.p.<plugin>.client`, signed by a per-plugin key certified for `rookery.p.<plugin>.` under the web root key, sealed in Postgres. Module files go to the hub's modules directory.
- Bun is found at `$ROOKERY_BUN`, `/usr/lib/rookery/bun` (where the install puts it, checked by SHA-256, or from `--bun FILE`) or on the PATH. Without it, `rookery serve` runs without plugins and live documents, with a warning.

## 11. Provisioners and machines

A provisioner is a facet of the nest that offers it, implementing `rookery.provisioner@1`. The built-ins are `incus/server` (containers, VMs) and `docker/engine` (containers), small REST clients over the engines' sockets in `rookery/machine/incus` and `rookery/machine/docker`, held to the real engines by `make engine-contract`.

- A kind's create arguments are the input struct of a `createMachine` method the provisioner facet adds (types 1024 and up, method 100), with `rookery.ui.label`, `help` and `default`; a capability is "the method exists". `Machines.create` carries the arguments as a `ValueMap` by field name (a `Dynamic` cannot name another facet's type), and the hub checks them against the provisioner facet's struct before it starts the job.
- `rookery.provisioners` is not a registry: `list` returns the hub's facets implementing the interface, with the caller's level, and `check` asks one. Rookery stores only machines and which facet holds each (`rookery/machines/store`).
- `rookery.machines` has typed methods, `exec` among them.
- The engine's connection is the nest's: the Incus provisioner uses the local socket in the default project, and `incus/vm` takes `ROOKERY_INCUS_VM_SOCKET` from rookeryd's environment for an Incus that can boot VMs (the e2e's nest in a container uses it).
- A machine gets the nest's own binary and a one-time invite through the engine's exec and file API, runs `rookery host join`, and is applied with its profile. An apply that would drop a provisioner that machines still use is refused.
- Machine images (`rookery/machine/image`, `make machine-images`): Ubuntu 24.04 with systemd, ansible-core and the role's base packages, one recipe for Docker and Incus (the apply tests' image is a variant of it), rebuilt on change and weekly. The VM image sets its templates to `create_only` to work around a reboot loop in Incus 7.5.0 and 7.5.1.
- Machine endpoints are dialled by the nest's rookeryd and handed to the caller as a byte stream through the hub. Machines with Nebula are also reachable at their overlay address.

## 12. Hub bootstrap and ownership

1. The install writes the hub's config: overlay listen address, a self-signed certificate (pin in the data directory), OIDC settings, and a bootstrap administrator whose credential only the `rookery` account can read.
2. Rookery connects as the bootstrap administrator and commits a document that registers node `rookery` and grants it `manage` on `sparrow.hub.admin`.
3. It confirms over a new session, dials in as `node:rookery`, and does everything else as that node.

Rookery is the only writer of the hub's document, computed from its Postgres state: nodes and links, `grants`, `interfaces`, and the `ref.web` extension. Every commit carries `confirmWithinMs` (30 s by default: three times the 10 s a call may take, since a confirmation is three calls) and is confirmed, over a new bootstrap-administrator session, only once Rookery's own session still reaches `sparrow.hub.admin`. A confirmation that runs out of time is tried again within the window. One that fails for good rolls back at once, so a bad commit is undone and a slow good one is not. Rookery watches the hub, shows node state in `rookery.hosts`, overwrites anyone else's commit, and groups commits to about one a second. The bootstrap credential stays for break-glass.

## 13. What Sparrow needs

Nebula gives ordinary IP addresses, so Sparrow's links, pins and credentials work unchanged. Sparrow provides: introspection and role claims against Zitadel v4; the pipe binding on a Unix socket with peer credentials; dialing over another network stack and 1252-byte initial packets; a call's groups forwarded to nodes. Rookery raises credit on its byte-stream calls, since over a 10 ms round trip WebSocket's 64 KiB default credit caps it near 6 MiB/s.

### Many facets

One facet per applied feature per host means 100 hosts with 100 features is 10,000 facets, nearly all copies of about 100 definitions. The hub keeps that cheap, generically:

1. A change recomputes only the viewers whose visible set changed, and sends them a delta.
2. Definitions are sent and held once by hash; each instance is a name and facet ID.
3. Sessions with the same view share decoded schemas and codecs.

Facet references changed the wire form, so Sparrow speaks protocol version 2 and refuses a peer that offers only 1 with `GoAway(unsupported_version)`, saying which versions each side speaks. A bump fits the handshake's existing negotiation; speaking both versions would mean encoding every schema and delta twice.

Budgets, checked by `make bench-hub` in Sparrow's repository, at 100 nodes × 100 feature facets (about 100 distinct definitions) with 20 see-everything sessions:

| Measure | Budget |
| --- | --- |
| A see-everything session's schema | Under 2 MB |
| Its memory | Under 30 MiB |
| A commit reaching every session | Under 2 s |
| One node's facet change | Recomputes only the views that see it |

## 14. Clients

### The CLI

`rookery` is a Sparrow client with embedded Nebula and OIDC sign-in with PKCE, for Linux, macOS and Windows. The host-side commands (`hostd`, `host join`, `box`, `media enrol`) are Linux only.

- **Addressing:** hosts by name or id, features as `PLUGIN/FEATURE`, actions as `rookery run HOST PLUGIN/FEATURE.ACTION [K=V…]`, such as `rookery run anvil backup/restic.snapshot`, which calls the method on `host.<id>.f.<plugin>.<feature>` and streams its output.
- One `K=V` parser (`rookery/cli/kv.go`, over `sval.ParseText` and `StructFromPlain`) reads values against a struct type: the peer's schema for machines and feature methods, a feature's `Config` from the catalogue for `profile set --feature`, and the role's `Settings` for `--setting`. A profile's words name only the fields they set; the hub fills the defaults and checks the whole value.
- `--json` output is derived from the schema by field names (`sval.ToPlain`, the CLI's `plainOf`) for hosts (list, invite, status), profiles, the catalogue (`profile features --json`), plugins, sources, reviews (`plugin check` builds the same `PluginReview` locally), provisioners, machines and `run`. Only output with no schema behind it (`mesh status`, `mesh invite`, `server status`) prints its own shape.
- `rookery machine create|list|delete|start|stop|exec|logs|seed`; `rookery provisioner list|check`; `rookery host remove HOST [--destroy-machine]`.
- The command reference in the docs is generated by `rookery help --markdown` and checked by `make cli-reference-check`.

### The console

The console lives in Crow, as `integrations/rookery`; paths in this section are relative to it. Rookery publishes no module for it: Crow mounts it locally for each `rookery.console` facet. Places: overview, hosts, machines, provisioners, plugins, access, mesh, jobs, audit. A terminal is a view of a host session. It draws in any shell. `rookery/cmd/webdev` (`make dev-hub`) runs a hub, `rookery serve` and a rookeryd, and Crow's e2e drives its page against it in headless Chromium.

Forms come from Sparrow schemas: one `SchemaForm` (`web/src/views/schemaform.tsx`) over the UI kit's `fieldsFor` draws a struct type's fields from their `rookery.ui.*` annotations (`label`, `help`, `secret` through `fieldsFor`; `default`, `choices` and `group` in `web/src/schema.ts`) and gives back the struct's value. It draws the profile editor (a host's Profile tab: its type and its features, each feature's config from the stored definition's `Config`, with `Profiles.check` showing problems at their fields, then `Profiles.put` and apply), plugin settings (the definition's `settings` struct), machine create (the provisioner facet's `createMachine` arguments struct) and feature actions. `FacetMethods` (`web/src/views/methods.tsx`) lists a live facet's methods from the hub's schema, opens SchemaForm on each input (a field whose `choices` names a method of the facet offers that method's output lines) and streams the output; the host's actions page shows it for each `f.*` facet. The plugin view and the install and accept review show the permissions in plain words (`format.ts` `PERMISSIONS`, checked against `plugindef.Permissions` by a test) and the definition: features with their config fields and actions, settings, collections, webhooks, schedules, connections, space kinds and migrations. Hosts come from one `Hosts.watch`; a process's output streams from a read-only `Sessions.attach`. `web/src/api.ts` is typed by `generated.ts` (`Api.call` takes the interface's method and its input type); `web/test/fake.ts`'s handlers are typed the same and a test fails when it answers a method no interface has.

**Flows.** A task of more than one real step is a flow (`sparrow.flow@1`), stepped with the kit's `createSteps` (back, next with its check, busy and error, final steps); `web/src/views/flows.tsx` has what the console's flows share (following a job, waiting for a host to come online, the progress step). Flows: add a host (over SSH from the server or with an invite, then live progress until it is online and applied), make a machine, invite a person's machine (waiting until it joins), add a person (then their machine's invite), install plugins or accept a newer commit (choose, review, job), roll out. A single form stays a dialog or a prompt: grant, add a source, a source's trusted keys, a webhook secret, rename, labels, reset a password.

**Admin parity.** The console covers users, groups, grants, plugins and sources (with their keys), profiles, hosts (add, invite, rename, labels, apply, roll-out, remove), machines, provisioners, jobs, audit, mesh invites and revocation. CLI only, on purpose: `server status` and `server doctor` (they need root on the server: docker, nft, the secrets folder; serve runs as `rookery`), `server install`, `mesh join|ca|keygen|daemon|proxy`, `media`, `host join`, `hostd`, `box` (they act on the machine they run on), `plugin key new` and `plugin sign` (an author's key stays on the author's machine), `login`, `logout`. Left for later: `machine seed` (the cloud-init writer is Go; the console would need it on the server), `host remove --destroy-machine` (the machines page deletes a machine with its host).

Browsers reach the hub through the Sparrow desktop app, on the hub's client edge (section 6), or over the mesh for a private server.

## 15. Installing and setting up

The remote install copies the binary over SSH and runs the local form there, so the two can't drift.

| Command | Runs on | Does |
| --- | --- | --- |
| `rookery server install root@ADDRESS` | Operator's machine | Installs over SSH, then joins this machine to the mesh and signs in on the edge |
| `rookery server install` | The server | The same from its shell; ends with an invite for the first person |
| `rookery host add`, `host invite`, `host join` | Signed-in machine, the host | Enrolment (section 8) |
| `rookery mesh join INVITE` | A person's machine | Joins the mesh and signs in |
| `rookery server status`, `doctor` | The server | What is unhealthy, and the command that fixes it |
| `rookery server firewall confirm\|revert` | The server | Keeps or removes the install's host firewall |

Running the install again upgrades the binary and units. `curl -fsSL …/install.sh | sh -s -- server` checks the binary against `SHA256SUMS` and runs the install; `host INVITE` runs `host join` instead. `install.ps1` installs the CLI on Windows.

An install runs preflight (every problem at once, each with its fix), shows a plan (`--plan` stops there), asks only what has no default (the lighthouse's public address, the first admin's email; `--yes` takes defaults), then runs steps that each check first, so a rerun resumes. Flags, `--yes` and `--plan` cover scripts. `--nest` (or a server that is one already) makes the control host a nest of its own, for a one-machine set-up: `Local.enrolNest` on the local socket adds the host with its hub link and profile but no certificate, and its rookeryd runs on the control host's `rookery-mesh` unit and certificate, taking `Mesh.configure` by revision only and renewing nothing. `host join` refuses the control host, which would install a second Nebula. The step applies the nest once; while the server is a nest its firewall lets DHCP and DNS in from the Incus bridges.

| Step | Installs |
| --- | --- |
| System | Docker from Ubuntu's packages; a host firewall allowing only SSH, Nebula's UDP port and the edge, which reverts after 3 minutes unless `server firewall confirm` comes from a new SSH connection |
| Mesh | The CAs, certificates for hub, Rookery and lighthouse, the `rookery-mesh` unit |
| Data | Postgres in a container, or `--database-url` |
| Identity | Zitadel and its proxy, which fetches the edge's certificates, or `--oidc-issuer` |
| Hub and Rookery | Their units and config, and the bootstrap of section 12 |

Generated secrets are files in `/var/lib/rookery/secrets`. `--images FILE` loads container images from `docker save` output. **The offline CA** is made on the operator's machine when installing over SSH (`~/.config/rookery/servers/ADDRESS`; the key never reaches the server, and `rookery mesh ca export` copies it out). From the server's shell, the install takes `--offline-ca-out PATH` or `--single`.

### Server config

One file, `server.json`, with the hub's settings as a `hub` section, and one data directory. `LoadClient` derives the client from `endpoints.json`, `ca.pem` and the socket. Files that must exist first: `endpoints.json`, the secrets directory, a host's `host.json`, credential and mesh files, and the media's seed files.

### Installer media

One image is both ISO and USB image: Ubuntu Server's live ISO remastered (`rookery media build`) with the binary, an autoinstall, the disk policy and optionally an invite. `media fetch` downloads the ISO against `SHA256SUMS`; `media flash` writes only to a whole removable disk with nothing mounted, after the person types its path. The installer picks the disk by policy (never the stick), installs offline in about two minutes, stages enrolment and powers off. On first boot `rookery media enrol` joins with the baked invite or asks for one. `recipes/rescue-install` installs Ubuntu 24.04 from a provider's rescue system and, with `--invite FILE`, enrols it on first boot.

## 16. Break-glass

| What fails | The way in |
| --- | --- |
| The hub | `rookery` on the control host reaches `rookery serve` over its local socket (`rookery.local`), without a token. The hub's bootstrap administrator credential is in a file there |
| Zitadel | The local socket, and the bootstrap administrator, which needs no provider |
| Rookery | Hosts keep running; terminals and files still go through the hub |
| Nebula on the control host | Public SSH, which its host firewall leaves open |
| Nebula on another host | Whatever SSH the host had before enrolment; Rookery doesn't manage it |
| SSH as well | The provider's console, rescue boot, `incus console` |

A host's Nebula config reverts unless confirmed. After `Mesh.configure` rookeryd waits for the mesh daemon to pick up the files, then opens a fresh connection to the hub's mesh address (a new TLS handshake over QUIC through Nebula as it now is) and closes it; the hub session and the calls running over it are left alone. rookeryd takes `Mesh.confirm` only once that probe succeeded and answers `unavailable` before; `rookery serve` retries the confirm until the window's last tenth, so a confirm that lands proves the host still reaches the hub. A host that does not reach it in time reverts, the server logs it and tries again after five windows.

## 17. Repository, build and CI

```text
go.work
rookery/       domain, CLI, rookeryd, box, cmd/, the role, built-in plugins
platform/      api/ (what the domain uses), store, data, jobs, facilities, plugin runtime
interfaces/    interface documents, conform, generator, vectors
api/           @rookery/api, the generated TypeScript types
sdk/, host/    the plugin SDK and the extension host
recipes/, docs/, plans/
```

- `platform` never imports `rookery`; `rookery` imports only `platform/api`, and `cmd/rookery` wires the implementation in.
- Most behaviour is tested in one process: a hub, `rookery serve` and fake hosts linked by Sparrow's in-memory binding, with fakes of the platform, the engines and Ansible. `hubserver` is tested in process with OIDC against an httptest issuer, connected with `hubclient`.
- Nebula is tested in user space; one end-to-end test uses real TUN. Postgres tests share one container, with a database cloned from a template per test.
- Fakes are held to reality by `make engine-contract` and `make apply-contract`.
- Each CI job is one `make` target or script that runs the same on a laptop.

| Changed | Runs |
| --- | --- |
| `rookery/` | Domain tests, vet, lint, domain e2e |
| `platform/` | Platform tests on Postgres, data conformance |
| `platform/api/`, `interfaces/` | Both, plus integration |
| `sdk/`, `host/` | Bun checks, extension host tests |
| `cmd/` | Integration: the whole binary on Postgres |

`ci.yml` chooses jobs by path filters, with a `ci` job summing them up for branch protection; integration also runs on `main`. The machines job is off pull requests' path unless one is labelled `machines`; there it runs `engine-contract` and the machines-only e2e (`make e2e-machines`) from a server in the test's process; the full `make e2e`, from the install over SSH, runs nightly and on `main`; `make apply-contract` runs when `rookery/provision/**` or plugin tasks change, and nightly. Caches are keyed by content: Go's by its sums and sources, Sparrow's built desktop page by commit, the machine images by recipe and week. `docs.yml` has path filters and runs Vale, the CLI reference check and the site's checks. `media.yml` runs `make boot-test` (QEMU, both images against an in-process hub) weekly and by hand. `rookery/e2e` is the install's own module, driving Zitadel's login with chromedp on a fresh Ubuntu in Incus. `make dist` builds static binaries for Linux, macOS and Windows with `SHA256SUMS`.

| Budget | |
| --- | --- |
| A pull request, push to result | 5 minutes |
| Build, vet, lint, unit tests | 2 minutes |
| `go test` on a warm laptop (`make go-test`) | 30 seconds |
| One end-to-end test | 20 seconds, except those creating real machines |

A PR over budget says why or brings it back. Go's test cache does the skipping. Nothing slow or flaky blocks a PR: QEMU boots and soak tests run on a schedule, and a flaky test is quarantined the day it's seen. Unit tests start first, and other jobs are cancelled when they fail.

## 18. Open

### Build now

| Item | Section |
| --- | --- |
| Take Sparrow's protocol version 2 (branch `u-format`) once it is on `rookery-prereqs`: Go and the host and web bundles move together, since a version 1 peer is refused | 13 |

Built: plugin signatures over the review's digest, with keys trusted per source (section 10); the SDK's read-only `rk.api.hosts` for `hosts:view` (section 10); Sparrow's protocol version 2 for facet references, with version 1 peers refused by `GoAway(unsupported_version)` (section 13).

### Build later

| Item | Why it waits |
| --- | --- |
| `ops` certificates | Needed for SSH over the mesh |
| SSH limited to `rookery_ssh_from` | Break-glass hardening |
| A rekey command | The key id is ready for it |
| Mesh CA rotation (`Ca.rotate`) | Not in `rookery.mesh@1` until it is built |
| Plugin folders written from the database at takeover | Today only the server that installed a plugin has its folder |
| Blob storage a standby can share | Blobs are a local directory |
| `rookery server uninstall` | Deferred |
| The mesh TLS CA in the user's trust store | The CLI and the SOCKS5 proxy cover it |
| A lighthouse on its own host | The control host serves |
| Docker containers with their own Nebula identity | A Compose sidecar first |
| DNS-01 (Cloudflare) for an edge Let's Encrypt can't reach over HTTP, such as a Tailscale address | Needs a Caddy build with a DNS module; Rookery's CA covers it for now |
| Setting up a relay host's forward from Rookery | The docs' nftables table does it by hand |
| Signed commits for git sources | If wanted |
| Sparrow: credit growth, a `sparrow.doc` annotation, error-detail types counted as reachable, a fuller `node.FacetBuilder`, a CBOR diagnostic writer | Nothing blocks on them |
| Removing the VM image's `create_only` | Once Incus 7.5.x is gone |

### Dropped

`local` and `connector` host types; `ext.<id>` nodes and remote Incus over HTTPS; plugins as nodes or in other languages; host services, `actions.json`, and the `Secrets`, `Registries` and `Channel` host services; `rookery server upgrade`; `server install --answers`; Hatchery's signatures and `--min-age`; Parrot (rookeryd runs terminals itself); `make e2e-mesh`; the separate apply image.
