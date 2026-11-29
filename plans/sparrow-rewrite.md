# Rookery on Sparrow and Nebula

Status, 2026-11-29: the system described here runs, and the repository holds only it (the Rust tree is at the local tag `rust-final`). The decisions of the 2026-11-29 review are not built yet: the plugin model, provisioners on Sparrow, rookeryd's own state, the removed host services, one server config, the CLI, console and CI changes, and Sparrow's many-facets work. The text marks each such item **(open)**, and section 18 lists them all.

Rookery is written in Go and speaks only Sparrow. It is a node of a Sparrow hub and administers that hub through `sparrow.hub.admin`. Nebula is the network, and Rookery is its certificate authority. Rookery ships no shell, only a web module that draws in whatever shell the Sparrow client runs. The platform (store, data, documents, jobs and the other facilities) is part of Rookery, as a semi-detached module. The measurements behind the numbers here are in `spikes/`.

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
5. No Hatchery and no shell.
6. API first. Every capability is a facet, for any caller. The CLI and the web module are consumers like any other.
7. The platform is Rookery's, semi-detached. Rookery's parts and other applications, Crow included, depend on Rookery's contracts.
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
| `rookery hub` | Control host | Hub | Listens on its overlay IP. Rookery deploys it |
| `rookery serve` | Control host | Node `rookery`, the hub's controller | Domain and platform in one process on one Postgres. Holds the online CA |
| Extension host | Child of `rookery serve`, on Bun | Peer over the pipe binding | Runs plugins' server code, one worker per plugin |
| Zitadel | Control host, containers | none | Its own database in the same Postgres |
| `rookeryd` | Every host, as root | Node `host.<id>` | Dials in |
| `box` | On a host | Client of rookeryd over a Unix socket | Never reaches the hub |
| `rookery` | A person's machine | Client | OIDC sign-in, over the mesh |
| `rookery mesh daemon` | Machines with system Nebula | none | rookeryd writes its config and renews its certificate |

One `rookery` binary holds all of these but Postgres and Zitadel, each run from its own systemd unit; the extension host is an embedded Bun bundle. The hub is its own process so a Rookery crash or upgrade doesn't drop sessions. The platform runs inside `rookery serve` and the domain calls it through Go interfaces; everyone else calls its facets, so it could move to a node of its own later.

## 3. Nodes, facets and calls

Node IDs are stable and match `[a-z0-9-]+(\.[a-z0-9-]+)*`. Host names change; host ids don't. Facet names use dots throughout.

| Node | Facets |
| --- | --- |
| `rookery` | Domain: `rookery.hosts`, `.profiles`, `.provisioners`, `.machines` (today `rookery.resources`, **open**), `.mesh`, `.plugins`, `.access`, `.console` |
| `rookery` | Platform: `rookery.data`, `.spaces`, `.entities`, `.documents`, `.connections`, `.storage`, `.settings`, `.secrets`, `.blobs`, `.jobs`, `.topics`, `.events`, `.notify`, `.schedules`, `.audit`, `.users` |
| `rookery` | Plugins: `rookery.p.<plugin>` and below (section 10). On the local socket only: `rookery.local` |
| `host.<id>` (32 hex digits) | `host.<id>` (`rookery.host@1`); `host.<id>.f.<plugin>.<feature>` per applied feature (`rookery.feature@1`, **open**); `host.<id>.prov.<plugin>.<type>` per offered provisioner (`rookery.provisioner@1`; today `prov.<plugin>-<type>`, **open**) |

There are no other nodes. The module and the CLI show host names from `rookery.hosts`, mapped by `implements` and a `rookery.host.id` annotation.

- **Control** (apply, provision, profiles, roll-outs): client → hub → `rookery`, which calls `host.<id>` as `node:rookery` with the caller's context, so the hub checks both.
- **Data paths** (terminals, files, logs, port forwards, feature actions): client → hub → `host.<id>`. A Rookery restart doesn't drop them. Rookery decides who may through the grants it writes.
- **Platform:** applications and plugins call the platform facets with their own principal or the user's context.

## 4. Contracts and code

Interfaces live in `interfaces/` (IDL, `conform`, generator, test vectors, `gen-check`) and are published through `ref.interfaces`.

| Interface | Covers |
| --- | --- |
| `rookery.host@1` | Status, power, update (**open**), sessions, files, units, logs, processes, network (dial, connect, listeners), apply, mesh |
| `rookery.feature@1` | `state` (applied config, units, plugin version, last apply) and the feature's actions (**open**) |
| `rookery.provisioner@1` | Typed create methods per machine kind, destroy, status, endpoints |
| Domain and platform facets | One interface each |
| `rookery.local`, `rookery.ext@1`, `rookery.exthost@1` | Internal; they move into `interfaces/` (**open**) |

Rules: no assumed client (no prompts, redirects or "open this link"); identity comes from the call, never a parameter; long work is a job, followed with `rookery.jobs.watch`; errors are Sparrow status codes with `ErrorDetail`; UI-only aggregates live in `rookery.console` and nothing else depends on them; the CLI uses no private surface. `conform.AssertImplements`, or a sibling check, fails when a declared method has no handler (**open**).

How the code fits together (**open**):

- TypeScript types for the SDK, the extension host and `web/src/api.ts` are generated from `interfaces/` by an emitter in `interfaces/internal/gen`. `sdk/src/wire.ts`, the hand-kept `sdk/src/generated` types and `host/src/bridge.ts`'s route table go. The worker protocol carries the generated `rookery.ext@1` and `rookery.exthost@1` calls. `web/test/fake.ts` is checked against the interfaces.
- One explicit module list passed to `serve.Options` replaces `facet.Register`, the blank-import registry and `facets.Build`'s init registry. One exported constructor builds `serve.Options` for main, webdev and tests (`Wiring.PlatformFacets` goes). Webdev runs the real `pluginsfacet` on `platformfake` (its fake goes), and webdev and testenv share wiring where it falls out.
- One `api.Actor` with groups replaces `facet.Caller` and `exthost.Caller`. One `sval`, in `interfaces/conform`, replaces both copies and `values.go`. One hub dialer replaces `hubdial.dial` and `hubclient.Dial`. Role levels are one table, `hubctl.BuiltinGrants`. The local facets are built once.
- Host status is a plain loop in `lead()`, not a `hosts.status` job under a lease.

Kept on purpose: `platform/api` and its apitest contracts, store, seal, leader and leases, the extension host's tokens, `plugins/relay.go`'s prefix model, `plugins/signer.go`, `hubctl`, the local socket, `platformfake`, `testenv`, the engine fakes and their contract tests.

## 5. The platform

| Part | What it is |
| --- | --- |
| Store | Postgres only, pgx, numbered migrations. Schema `rookery`; plugins' collections in `p_<plugin>` |
| Data | Collections, the structured filter (`FILTER.md`), live queries and the change feed as Sparrow streams, entities, references, history, search, raw SQL for plugins |
| Jobs | Jobs, leases, durable topics, at-most-once events, notify, schedules, webhooks |
| Facilities | Settings, storage with revisions, secrets, blobs, connections, grants, audit, users and groups |
| Documents | Go keeps tables, versions, indexes and permissions. The live Yjs replica and its sync stream run in the extension host, since Go has no Yjs |

These are Rookery's product platform and stay, built and tested. Plugins declare their use of them in the stored definition, as Sparrow types (section 10, built): `settings`, `connections`, `schedules` and `data` each `Declare` from it, and a value is checked by encoding it with its struct (`plugindef.CheckStruct`). `platform/internal/jsonv` is gone. Webhooks arrive on a small `/hooks` listener, on only when the server config names an address: the one exception to "no public port".

### Behaviour that binds

- **Leader lock.** One server per database leads, holding a session-level Postgres advisory lock on its own connection outside the pool. It checks that connection every second; a check over 3 s counts as lost, and the leader steps down. Only the leader holds the hub link, runs jobs and runs the leader's loops. A standby never dials in while the leader runs, since a node that dials in again replaces the old session.
- **Standby takeover, in order:** take the lock; write what lives in local files from the database and blob store (plugin folders, the extension host's state); then dial in as `node:rookery` and start the job worker, which first fails the attempts the old leader left running; then resume the loops (hub watch, mesh pushes, host status). Leader and standby share the blob store. Writing plugin folders is not built (section 18).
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
| Online | Sealed in Postgres. The install makes it as a file; `rookery serve` imports it on first start | `host`, `node`, `machine`, `user` |
| Offline | The owner's machine or a hardware key | `hub`, `rookery`, `lighthouse`, `ops` |

- The CAs are restricted by group, not network (Nebula compares prefix lengths, so both need the whole range). Firewall rules match both `group` and `ca_name`, so a `hub` certificate from the online CA matches nothing. A leaked online key gives host-level identities only; Sparrow's credentials, pins and grants still guard everything above the network.
- `--single` puts both in one CA on the server, for a lab.
- The offline CA signs the control host's certificate for a year; renewing it means running the install over SSH again.
- Host certificates last 7 days and renew at half-life; user certificates 30 days. The online CA lasts a year and rotates by adding the new one, re-issuing, then dropping the old.
- **Renewal:** rookeryd checks every minute, makes its own key pair and sends only the public key to `rookery.mesh.renew`. Rookery fills in address and groups from its records and limits the rate.
- **Revocation:** short lifetimes, and a blocklist pushed to every rookeryd, which Nebula reloads on SIGHUP. A host offline past expiry falls off the mesh and is re-enrolled.

### Addresses, names, groups

- Addresses come from `10.42.0.0/16` by default, set at install; infrastructure gets `10.42.0.0/24`. The allocation is a Postgres table.
- The hub is `hub.mesh.internal`, Zitadel `id.mesh.internal`. Rookery hands these names out with the mesh config; embedded Nebula resolves them itself, system Nebula and rookeryd write `/etc/hosts`. The lighthouse's DNS serves host names.
- A small X.509 CA, apart from the Nebula CAs, signs Zitadel's certificate. The CLI uses its copy in the mesh directory. The hub keeps a self-signed certificate and pin.
- Groups are by role, never by person. Rookery writes each host's inbound firewall:

| From | To | Port |
| --- | --- | --- |
| `host`, `node`, `machine`, `rookery`, `user`, `ops` | `hub` | The hub's port, UDP and TCP |
| `user`, `ops` | `hub` (Zitadel) | 443 |
| `ops` | Every host | 22 |
| `node` | Its own machines | What the provisioners need |
| Everyone | `lighthouse` | Nebula, DNS |

- Rookery pushes config with `Mesh.configure` and a revert window; rookeryd reverts unless `Mesh.confirm` comes in time, over a hub session it dialed after the change (section 16).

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

| Who | Principal | Authenticated by |
| --- | --- | --- |
| A person or service account | `user:<sub>` | An OIDC access token at the hub |
| Rookery | `node:rookery` | A link credential made at install |
| A host | `node:host.<id>` | A link credential made at enrolment, with the hub's URL and pin |
| The agent on a host | none at the hub | Peer credentials on rookeryd's socket |
| A plugin's server code | `node:rookery`, with the user's context | The plugin's permissions and a per-call token, checked by Rookery |

Nebula decides who can reach whom; Sparrow decides who is who and who may call what. Rookery never maps overlay addresses to principals.

**Grants.** Users are rows per issuer and subject, made at first sign-in. Grants on hosts are compiled into `ref.policy` entries such as `[user:alice, host.<id>, use]` and `[group:ops, host.*, manage]`. Methods carry `sparrow.level`: `manage` for root, `use` for the agent. The hub forwards a call's groups to nodes (metadata key 38), so rookeryd and Rookery give the local, admin and ops groups their levels. Members get `use` on `rookery.hosts` and are checked per host. Triggers on grants, owners and parents push a change to the hub at once instead of on the 30 s resync. Records are checked in Rookery (section 5). Uninstalling a plugin removes the grants on its facets.

## 8. Hosts and rookeryd

Host types are `managed`, `node` and `workstation` (open question in section 18).

- rookeryd keeps sessions in memory; they end when it restarts. Files act as the agent through per-thread file-system credentials. `Processes` and `Network` stay: built, tested, used by the console.
- Built-in operations are typed methods of `rookery.host@1`: `Host.status`, `Host.update` (apt upgrade as root, returned as a `Session` the caller follows), `Host.power` (which covers reboot). The `Actions` service, `actions.json` and `ROOKERY_ARG_*` for built-ins are gone.
- Files on the host: `host.json` (`id`, `name`, `hub`, `pin`), the credential and the mesh files. Nothing else.
- **rookeryd's own state** is `/var/lib/rookeryd/record.json`: the agent and operator accounts (`agent` until a workstation's apply names them, or the `--agent` of `host join`), the last apply, the last one that succeeded, and its type and features (each feature's definition, the plugin's version and its config without secrets). rookeryd writes it from the request and the run's result, and hands the role its own facts in `local.json` beside the bundle's vars. Not files the role writes; the agent's home is the root for files. Going: `rookeryd.json` and its SIGHUP reload, `Roots`, `ReadOnly`, `Workspaces`, `Units`, `applied.json`, `provision.ReadApplied`, `rookery_applied_file`, `applied.yml`, `Offer.Settings/Aliases/Fingerprint`, `Applied.Units`.
- **Removed:** host services (`services.go`, `services.json`, `Services.list`, `HostService`, `box services`); the `Secrets` and `Registries` services and their files (a feature's secrets are config fields marked `rookery.ui.secret`, delivered with the apply); the `Channel` service, `box publish/listen` and `channel.json`; the `Host.screenshot` stub. Code that runs on hosts gets designed when a real case arrives.
- `rookery.hosts@1` implements `Hosts.remove`, `update` and `watch`, and drops `credentials`, `Actions.actions/act`, `Messages` and `Registries`. `Hosts.remove` is a job; with `destroyMachine` a provisioned host goes with its machine through `resources.destroy`, without it the machine stays and loses its host. `conform.AssertImplements` fails for a bound facet with a declared method that has no handler. `Ca.rotate` went from `rookery.mesh@1`, as nothing implemented it.

**Enrolment.** Every route ends in `rookery host join`, which installs Nebula with a certificate and rookeryd with its credential and the hub's URL and pin. Rookery then registers `host.<id>` in the hub's document.

| Route | First contact |
| --- | --- |
| Incus or Docker machine | The node's rookeryd pushes its binary and an invite through the engine's API (section 11). No SSH |
| Existing server | `rookery host add NAME [USER@]ADDRESS`: its SSH key, or a password or key used once, with the host key recorded. It runs `host join` over SSH with the invite on stdin, using `sudo -n` for a non-root user, who becomes the agent account. The invite lasts an hour, once |
| Behind NAT, a laptop | `curl … \| sh -s -- host INVITE`. Needs only outbound UDP to the lighthouse |
| Cloud machine | A cloud-init seed from `rookery machine seed`, with an invite valid 24 hours |
| Bare metal | The installer media (section 15) |

## 9. Applying and features

Ansible runs on the host. Rookery builds a bundle (a tar.gz with the role, the profile's plugins and the variables) and streams it to `Apply.apply`. rookeryd unpacks it privately, runs `ansible-playbook -c local` (installing ansible-core with apt if missing), and streams the output back as the job's log. The role lives in `rookery/provision/ansible`, embedded in the binary.

- **Profiles** are stored as numbered revisions; a host without one has revision 0, from its type. A profile is a list of feature instances, each a value of its feature's config type.
- **Roll-outs** apply at most 4 hosts at a time, each as a child `hosts.apply` job.

### Features (built)

- A feature's config is a Sparrow struct type, with `rookery.ui.*` annotations: `label`, `help`, `default`, `secret`, `choices`, `group` (and `multiline` for long text). The role's own settings are one too: the struct `Settings` of `provision.RoleFacet`, with `rookery.hostTypes` on the settings only workstations take.
- `Apply.apply` carries the profile's features in its order (`AppliedFeature`: plugin, version, the stored `FeatureDefinition`, and the config encoded as a value of the feature's `Config` with every default filled in). The bundle holds the role, the plugins' folders and `vars.json` (type, revision, role settings). rookeryd decodes each config into `rookery_<plugin>_<field>` and writes `rookery_features` into `local.json`: id, plugin, packages, tasks, script, guide and those variables. The role reads only that, never `plugin.json` or the definition.
- After an apply that succeeds rookeryd publishes `host.<id>.f.<plugin>.<feature>` for each feature, implementing `rookery.feature@1` (`Feature.state`: the config without secrets, units, plugin version, the apply). The facet's definition is the interface's plus the feature's own facet document from the plugin (Config, actions in the service `Actions`) with the feature's IDs moved past the interface's (`hostd.ComposeFeature`). It holds nothing of the host, so identical features on many hosts share one definition; the host is only in the name. The facets are those of the last good apply, rebuilt from the record when rookeryd starts.
- **Actions are methods** of the feature facet: input a struct, output a line stream or a byte stream for a terminal, annotations `rookery.confirm`, `rookery.account` and `rookery.extends`; root needs `sparrow.level: manage`. An action runs the feature's script (`/usr/local/lib/rookery/features/<plugin>-<feature>`) as the agent or root with the action's name and then the input's fields, in their order, as arguments (a bool `true`/`false`, a list one item a line, an absent field `""`), stdout and stderr streamed as lines, or on a terminal as bytes; a non-zero exit fails the call with failed_precondition after the output. Because an action is a method of the host's own facet, it reaches the host by the same path as any other call.
- **Dynamic choices** name an action of the same feature whose output lines are the choices (backup's `restore` names `ids`); the console offers them only once the feature is applied, and before that the field is free text, or a static enum from the type. The host side is just the method; drawing it is the console's.
- **Offers are decided once,** by rookeryd: after an apply that succeeds, for each type a feature's definition offers (declared once, with its label), rookeryd publishes `host.<id>.prov.<plugin>.<type>` when it has an engine for it whose `Check` says ready; an Incus without QEMU offers no VMs, and `incus/vm` can name another Incus with `ROOKERY_INCUS_VM_SOCKET`. `Offered`, `appliedOffers`, the role's `rookery_offer` facts and `offers.yml`, the events' offers, the fake Ansible's "offers every type" and the describe-only fallback facet are gone.
- Access is the host's grants on its facets (`host.<hex>.*`), with each method's level deciding use or manage.
- The console's host actions page lists the host's `f.*` facets and runs their methods with SchemaForm, choices from a named method included (section 14); `rookery host status` lists each feature's facet and actions; `rookery run` is open.
## 10. Plugins

Every plugin in the repository is content for machines: Ansible features, scripted actions, provisioner offers. Server and client code exist only in the test fixture. This model is **open** except where marked built, and ships after Sparrow's many-facets work meets its budgets.

### The package (built)

A plugin is a folder `<id>/` with `plugin.json`, `plugin.ts`, tasks, scripts and a guide.

- **`plugin.json` (built):** `id`, `name`, `version`, `description`, `license`, `requires` (Rookery API range, other plugins), `entry` (`definition`, optionally `server`, `client`), `permissions`. Its JSON Schema is `platform/api/plugindef/plugin.schema.json`; `ParseManifest` checks it, refuses unknown fields and a `requires.rookery` this release is outside of. `apiVersion`, `commands`, `group`, `summary`, `provides` and `contributes` are gone.
- **`permissions` (built):** `machines:apply`, `data`, `sql`, `sql:direct`, `storage`, `jobs`, `webhooks`, `secrets:read`, `hosts:view`, `people:view`, each with plain words the review prints. A definition is checked against them: features need `machines:apply`, collections `data`, webhooks `webhooks`; a webhook's job is `<plugin>.<name>`; a feature's `requires` names features of the plugin or of one in `requires.plugins`. Server code's calls are held to them at run time (built): each per-call token carries the plugin's permissions, and `platform/facets` answers a facet they don't grant with `permission_denied` (`data`, `sql`, `storage`, `jobs`, `secrets:read`, `people:view` for listing people, and `hosts:view` for the read-only `rookery.hosts` the pipe serves: list, get and watch; settings, connections, topics, events, notify, audit and `Users.me` are free). `ExtHost.handle` needs `jobs`.
- **`plugin.ts` (built, minimal):** the SDK's `definePlugin`, `feature`, `action`, `collection`, `ui` and `data` builders over `t` emit rookery.plugin@1 `PluginDefinition` (interfaces/libs.go, types 576-582): features (label, host types, requires, packages, tasks, script, units, guide, offers with labels, and a Sparrow facet document per feature holding `Config` and the service `Actions`), collections (row types in one facet document, `rookery.data.*` annotations), webhooks, and whether it exports `migrate`. Fields carry `rookery.ui.label`, `help`, `default`, `secret`, `choices`, `group`; actions carry `rookery.ui.label`, `rookery.account`, `rookery.confirm`, `rookery.extends`. Settings (one struct, `rookery.settings.scopes`), connection types (a facet document per type with struct `Config`, `secret` fields as its secrets), schedules, space kinds and a collection's `entity` are in the definition too (built, types 583-586), installed by `SettingsPart`, `ConnectionsPart`, `SchedulesPart` and `DataPart` from the stored definition. The `Declare`-from-manifest functions are gone.
- Inline shell became script files with subcommands (`scripts/docker.sh status`, `scripts/unity.sh login` and so on). The backup repository, retention and paths, and Unity's editor version and modules are config fields. The role reads each feature's config as `rookery_<plugin>_<field>` with every default filled in, and what the definition says of it, from `rookery_features` that rookeryd writes (section 9), so a host needs no plugin.json parsing. A feature's script is installed as `/usr/local/lib/rookery/features/<plugin>-<feature>` and its actions run it through the feature's facet (section 9).
- **Typed contributions:** feature config and action inputs are Sparrow types. A profile holds each feature's config as a value of its `Config` by field name, and the role's settings as a value of `provision.RoleFacet()`'s `Settings`; `Check` fills the `rookery.ui.default`s and encodes the value with its type (`plugindef.CheckStruct`), then checks `rookery.ui.choices` and `rookery.hostTypes`. `rookery.profiles` `Profiles.catalogue` carries each feature's facet document and the role's, not argument lists. `provision.Argument` and `provision.Arguments` are gone (built). `Argument` and `ArgumentKind` remain in the core library only for `rookery.settings`' declarations, which plugin settings derive from the definition's settings struct (`runtime.SettingsOf`); moving them to the struct is **open**, with the console's settings form. `jsonv` is gone (built).
- The signature covering the manifest, the definition and every file is open; the review's digest (SHA-256 of the manifest and the encoded definition) is what install and accept check.
- **Built-in plugins (built)** (`backup`, `docker`, `github`, `incus`, `unity`, `host`, `workstation`) live in `rookery/plugins/<id>/`, embedded by the package there, with their definitions evaluated into `rookery/plugins/definitions/<id>.cbor` (`make plugin-definitions`; `make exthost-test` says when they are stale) so a server without Bun has them. `genbuiltin`, `provision/builtin/`, `make builtin-plugins` and `plugins/rookery/*/rookery` are gone.

**Sources (built).** A source is a folder or a git repository, recorded by the commit read (a folder's is the SHA-256 of its files; git is pinned from `git ls-remote`, fetched at depth 1). A newer commit installs only when someone accepts it. Check keeps the newer commit's snapshot, so review reads it at once.

### Install, upgrade, uninstall (built)

- **Install evaluates first.** `Plugins.review` evaluates `plugin.ts` in the sandbox and returns the manifest and the evaluated definition together with their digest; `rookery plugin review`, `plugin install` and the console show it. `Plugins.install` and `Sources.accept` take each plugin's digest, and the job evaluates again and refuses anything else. The platform's plugins store keeps the exact definition with version, source and commit. Profiles, the catalogue, the console and every apply read that stored definition.
- **The sandbox** is one `bun run` of the extension host's `sandbox.js` per call, with no environment, a time cap (10 s) and a memory cap (512 MB), killed when its time is up. It bundles `plugin.ts` with only `@rookery/sdk` and the plugin's own files importable, rejects dynamic `import` and `require`, and runs it in a worker with `fetch`, `WebSocket`, `Bun.spawn`, `Bun.file`, `process.env` and the rest replaced by refusals. Tests in `host/test/sandbox.test.ts` and `platform/plugins/sandbox_test.go` prove that network, files, processes and a definition that does not finish fail. `rookery plugin check DIR` runs the same locally.
- **Upgrades:** before a newer commit is accepted, every profile listing a feature of an updated plugin is checked against the new definition. Values that no longer fit are carried over by the plugin's `migrate` (run in the sandbox) into a new profile revision by `plugin:<id>`; without one the review says why and accept is refused. Collections change by code (built): `plugin.ts` exports `migrateData(tx, from)`, which an upgrade runs in the extension host before the new collections apply, with the version it upgrades from. Its steps (`renameField`, `dropField`, `renameCollection`, `dropCollection`, `purgeTrash`) go through `ExtHost.alter`, allowed only on a migrating token; rows through the plugin's data facet. A change the new definition can't apply by adding is refused unless a step made it. The manifest migrations and `rookery.plugin_migrations` are gone (migration 0210); `changeType` is not a step.
- **Uninstall** is refused while a profile lists one of its features. It removes grants, the record, the parts' collections and webhooks, and fails its waiting jobs.
- One record per installed plugin in `rookery.plugins` (migration 0200), the stored definition. `pluginsfacet`'s storage record and the `Halves` split are gone; a built-in plugin has a record only while it is turned off. `Plugins.contributions` is gone. `facet.Deps` has `PluginRecords` (always wired) and `PluginRuntime` (evaluate, migrate, install, needs Bun).

### Server and client code

- Server code runs in the extension host, one worker per plugin in one process. Setup calls are local, over the extension host's pipe. Per-call tokens enforce permissions; they guard the API, not memory.
- `rk.facet(name, builder)` with typed methods and `sparrow.level` is a plugin's API. Rookery publishes it under `rookery.p.<plugin>` through `platform/plugins/relay.go`, which accepts only names under the plugin's prefix (built). It replaces `rpc.handle`, `services.provide/call/stream`, the untyped `Rpc`/`Commands` facets and `rookery.level own|admin`. One plugin calls another through its facet, acting for the person.
- `rk.jobs.handle(kind, options, fn)` registers a job kind at runtime through a new `ExtHost.handle`, only under `<plugin>.*`. A job nobody handles waits. The push path to Bun stays; the unused `Workers` take/report service goes.
- Fixed webhooks and schedules are in the definition, so they queue jobs while the plugin is down. Data-dependent ones are added with `rk.webhooks.add`.
- The SDK calls the platform facets directly, with Sparrow status codes for errors. SDK APIs no server implements go: `env.*`, `terminals`, `pins`, `recents`, `activity`, `search`, `extensions`, `AppServices`, streams.
- Client code is a web module `rookery.p.<plugin>.client`, signed by a per-plugin key certified for `rookery.p.<plugin>.` under the web root key, sealed in Postgres (built). Module files go to the hub's modules directory.
- Bun is found at `$ROOKERY_BUN`, `/usr/lib/rookery/bun` (where the install puts it, checked by SHA-256, or from `--bun FILE`) or on the PATH. Without it, `rookery serve` runs without plugins and live documents, with a warning. Raw SQL needs the advisory lock functions the install seals as Postgres's superuser.

## 11. Provisioners and machines

A provisioner is a facet of the node that offers it, implementing `rookery.provisioner@1`. The built-ins are `incus/server` (containers, VMs) and `docker/engine` (containers), small REST clients over the engines' sockets in `rookery/machine/incus` and `rookery/machine/docker`, held to the real engines by `make engine-contract`.

Built:

- A kind's create arguments are the input struct of a `createMachine` method the provisioner facet adds (types 1024 and up, method 100), with `rookery.ui.label`, `help` and `default`; a capability is "the method exists". `act`, `collections`, `change`, `plan`, `ProvisionerDescription` and per-call `Config{settings,secrets}` are gone. `Machines.create` carries the arguments as a `ValueMap` by field name (a `Dynamic` cannot name another facet's type), and the hub checks them against the provisioner facet's struct before it starts the job.
- `rookery.provisioners` is not a registry: `list` returns the hub's facets implementing the interface, with the caller's level, and `check` asks one. `register`, `update`, stored settings and secrets, `Sync`, `ext.<id>` and remote Incus over HTTPS are gone. Rookery stores only machines and which facet holds each (`rookery/machines/store`).
- `rookery.machines` replaces `rookery.resources`; `Resources.actions` and `act` are gone and `exec` is a typed method. `ActionInfo`, `ActionResult` and `provision.Argument` are gone.
- The engine's connection is the node's: the Incus provisioner uses the local socket in the default project, and `incus/vm` takes `ROOKERY_INCUS_VM_SOCKET` from rookeryd's environment for an Incus that can boot VMs (the e2e's node in a container uses it).
- rookeryd still publishes provisioners as `host.<id>.prov.<plugin>-<type>`; the hub reads both that and `host.<id>.prov.<plugin>.<type>` until it moves (**open**, with features as facets).
- A machine gets the node's own binary and a one-time invite through the engine's exec and file API, runs `rookery host join`, and is applied with its profile. An apply that would drop a provisioner that machines still use is refused.
- Machine images (`rookery/machine/image`, `make machine-images`): Ubuntu 24.04 with systemd, ansible-core and the role's base packages, one recipe for Docker and Incus, rebuilt on change and weekly. The VM image sets its templates to `create_only` to work around a reboot loop in Incus 7.5.0 and 7.5.1.
- Machine endpoints are dialled by the node's rookeryd and handed to the caller as a byte stream through the hub. Machines with Nebula are also reachable at their overlay address.

## 12. Hub bootstrap and ownership

1. The install writes the hub's config: overlay listen address, a self-signed certificate (pin in the data directory), OIDC settings, and a bootstrap administrator whose credential only the `rookery` account can read.
2. Rookery connects as the bootstrap administrator and commits a document that registers node `rookery` and grants it `manage` on `sparrow.hub.admin`.
3. It confirms over a new session, dials in as `node:rookery`, and does everything else as that node.

Rookery is the only writer of the hub's document, computed from its Postgres state: nodes and links, `ref.policy`, `ref.interfaces`, `ref.web`. Every commit carries `confirmWithinMs` (10 s by default) and is confirmed, over a new bootstrap-administrator session, only once Rookery's own session still reaches `sparrow.hub.admin`, so a bad commit rolls back. Rookery watches the hub, shows node state in `rookery.hosts`, overwrites anyone else's commit, and batches commits to about one a second. The bootstrap credential stays for break-glass.

## 13. What Sparrow needs

Nebula gives ordinary IP addresses, so Sparrow's links, pins and credentials work unchanged. Done in Sparrow: introspection and role claims against Zitadel v4; views composed without copying every facet under the lock; the pipe binding on a Unix socket with peer credentials; dialing over another network stack and 1252-byte initial packets; a call's groups forwarded to nodes. Rookery raises credit on its byte-stream calls, since over a 10 ms round trip WebSocket's 64 KiB default credit caps it near 6 MiB/s.

### Many facets (open)

One facet per applied feature per host means 100 hosts with 100 features is 10,000 facets, nearly all copies of about 100 definitions. Today a see-everything session costs about 28 MiB and every change recomposes every view. Three generic hub changes:

1. A change recomputes only the viewers whose visible set changed, and sends them a delta.
2. Definitions are sent and held once by hash; each instance is a name and facet ID.
3. Sessions with the same view share decoded schemas and codecs.

Budgets, checked by `make bench-hub` in Sparrow's repository, at 100 nodes × 100 feature facets (about 100 distinct definitions) with 20 see-everything sessions:

| Measure | Budget |
| --- | --- |
| A see-everything session's schema | Under 2 MB |
| Its memory | Under 30 MiB |
| A commit reaching every session | Under 2 s |
| One node's facet change | Recomputes only the views that see it |

The plugin model ships after this passes.

Open, found while building the feature facets: `node.Node.Add` while the node is connecting can miss the new session's schema (`Connect` takes the node's config before `attach` sets the session, and an `Add` in between publishes to no session). rookeryd publishes its facets before it links; the fix belongs in Sparrow.

## 14. Clients

### The CLI

`rookery` is a Sparrow client with embedded Nebula and OIDC sign-in with PKCE, for Linux, macOS and Windows. The host-side commands (`hostd`, `host join`, `box`, `media enrol`) are Linux only.

- **Addressing:** hosts by name or id, features as `PLUGIN/FEATURE`, actions as `rookery run HOST PLUGIN/FEATURE.ACTION [K=V…]`, such as `rookery run anvil backup/restic.snapshot`, which calls the method on `host.<id>.f.<plugin>.<feature>` and streams its output (built; the facets themselves come with section 9).
- One `K=V` parser (`rookery/cli/kv.go`, over `sval.ParseText` and `StructFromPlain`) reads values against a struct type: the peer's schema for machines and feature methods, a feature's `Config` from the catalogue for `profile set --feature`, and the role's `Settings` for `--setting` (built). A profile's words name only the fields they set; the hub fills the defaults and checks the whole value.
- `--json` output is derived from the schema by field names (`sval.ToPlain`, the CLI's `plainOf`) for hosts (list, invite, status), profiles, the catalogue (`profile features --json`), plugins, sources, reviews (`plugin check` builds the same `PluginReview` locally), provisioners, machines and `run` (built). Only output with no schema behind it (`mesh status`, `mesh invite`, `server status`) prints its own shape.
- `rookery machine create|list|delete|start|stop|exec|logs|seed`; `rookery provisioner list|check`; `rookery host remove HOST [--destroy-machine]` (built).

### The web module

`rookery.console.web`, published by `rookery.console`, signed with the web root key, loaded eagerly. Sources are in `web/` (Solid on the UI kit); the bundle is embedded. Places: overview, hosts, machines, provisioners, plugins, access, mesh, jobs, audit. A terminal is a view of a host session. It draws in any shell. `rookery/cmd/webdev` runs a hub, `rookery serve` and a rookeryd for Sparrow's desktop page, and `make web-e2e` drives it in headless Chromium.

Forms come from Sparrow schemas (built): one `SchemaForm` (`web/src/views/schemaform.tsx`) over the UI kit's `fieldsFor` draws a struct type's fields from their `rookery.ui.*` annotations (`label`, `help`, `secret` through `fieldsFor`; `default`, `choices` and `group` in `web/src/schema.ts`) and gives back the struct's value. It draws the profile editor (a host's Profile tab: its type and its features, each feature's config from the stored definition's `Config`, with `Profiles.check` showing problems at their fields, then `Profiles.put` and apply), plugin settings (the definition's `settings` struct), machine create (the provisioner facet's `createMachine` arguments struct) and feature actions. `FacetMethods` (`web/src/views/methods.tsx`) lists a live facet's methods from the hub's schema, opens SchemaForm on each input (a field whose `choices` names a method of the facet offers that method's output lines) and streams the output; the host's actions page shows it for each `f.*` facet. The console's `Argument` forms are gone. The plugin view and the install and accept review show the permissions in plain words (`format.ts` `PERMISSIONS`, checked against `plugindef.Permissions` by a test) and the definition: features with their config fields and actions, settings, collections, webhooks, schedules, connections, space kinds and migrations. Hosts come from one `Hosts.watch`; a process's output streams from a read-only `Sessions.attach`. `web/src/api.ts` is typed by `generated.ts` (`Api.call` takes the interface's method and its input type); `web/test/fake.ts`'s handlers are typed the same and a test fails when it answers a method no interface has.

Browsers reach the hub through the Sparrow desktop app, whose local hub federates with Rookery's over the mesh. There is no public web edge.

## 15. Installing and setting up

The remote install copies the binary over SSH and runs the local form there, so the two can't drift.

| Command | Runs on | Does |
| --- | --- | --- |
| `rookery server install root@ADDRESS` | Operator's machine | Installs over SSH, then joins this machine to the mesh and signs in |
| `rookery server install` | The server | The same from its shell; ends with an invite for the first person |
| `rookery host add`, `host invite`, `host join` | Signed-in machine, the host | Enrolment (section 8) |
| `rookery mesh join INVITE` | A person's machine | Joins the mesh and signs in |
| `rookery server status`, `doctor` | The server | What is unhealthy, and the command that fixes it |
| `rookery server firewall confirm\|revert` | The server | Keeps or removes the install's host firewall |

Running the install again upgrades the binary and units. `curl -fsSL …/install.sh | sh -s -- server` checks the binary against `SHA256SUMS` and runs the install; `host INVITE` runs `host join` instead. `install.ps1` installs the CLI on Windows.

An install runs preflight (every problem at once, each with its fix), shows a plan (`--plan` stops there), asks only what has no default (the lighthouse's public address, the first admin's email; `--yes` takes defaults), then runs steps that each check first, so a rerun resumes. Flags, `--yes` and `--plan` cover scripts; there is no answers file. There is no `--node`: a node is a host of its own, and the control host's `rookery-mesh` unit is the lighthouse, so joining it as a host would install a second Nebula.

| Step | Installs |
| --- | --- |
| System | Docker from Ubuntu's packages; a host firewall allowing only SSH and Nebula's UDP port, which reverts after 3 minutes unless `server firewall confirm` comes from a new SSH connection |
| Mesh | The CAs, certificates for hub, Rookery and lighthouse, the `rookery-mesh` unit |
| Data | Postgres in a container, or `--database-url` |
| Identity | Zitadel, or `--oidc-issuer` |
| Hub and Rookery | Their units and config, and the bootstrap of section 12 |

Generated secrets are files in `/var/lib/rookery/secrets`. `--images FILE` loads container images from `docker save` output. **The offline CA** is made on the operator's machine when installing over SSH (`~/.config/rookery/servers/ADDRESS`; the key never reaches the server, and `rookery mesh ca export` copies it out). From the server's shell, the install takes `--offline-ca-out PATH` or `--single`.

### Server config (open)

One file, `server.json`, with the hub's settings as a `hub` section, and one data directory. `LoadClient` derives the client from `endpoints.json`, `ca.pem` and the socket. The online CA's key is staged in the serve directory and deleted once the authority loads it. Files that stay because they must exist first: `endpoints.json`, the secrets directory, a host's `host.json`, credential and mesh files, and the media's seed files.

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

A host's Nebula config reverts unless confirmed (built). After `Mesh.configure` rookeryd dials a new hub session through Nebula as it now is; the hub routes calls to it and sends the old one away. rookeryd takes `Mesh.confirm` only over a session made after the change, and `rookery serve` retries the confirm until the window's last tenth, so a confirm that lands proves the hub still reaches the host. A host that is not back in time reverts, the server logs it and tries again after five windows. Not built: `ops` certificates (nobody can reach port 22 over the mesh yet) and SSH limited to `rookery_ssh_from`.

## 17. Repository, build and CI

```text
go.work
rookery/       domain, CLI, rookeryd, box, cmd/, the role, built-in plugins
platform/      api/ (what the domain uses), store, data, jobs, facilities, plugin runtime
interfaces/    interface documents, conform, generator, vectors
web/           the web module
sdk/, host/    the plugin SDK and the extension host
plugins/, recipes/, docs/, spikes/
```

- `platform` never imports `rookery`; `rookery` imports only `platform/api`, and `cmd/rookery` wires the implementation in.
- Most behaviour is tested in one process: a hub, `rookery serve` and fake hosts linked by Sparrow's in-memory binding, with fakes of the platform, the engines and Ansible. An in-process `hubserver` test with OIDC against an httptest issuer, connected with `hubclient`, is **open**.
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

`ci.yml` chooses jobs by path filters, with a `ci` job summing them up for branch protection; integration also runs on `main`. `docs.yml` runs Vale. `media.yml` runs `make boot-test` (QEMU, both images against an in-process hub) weekly and by hand. `rookery/e2e` (`make e2e`) is the install's own module, driving Zitadel's login with chromedp on a fresh Ubuntu in Incus. `make dist` builds static binaries for Linux, macOS and Windows with `SHA256SUMS`.

| Budget | |
| --- | --- |
| A pull request, push to result | 5 minutes |
| Build, vet, lint, unit tests | 2 minutes |
| `go test` on a warm laptop (`make go-test`) | 30 seconds |
| One end-to-end test | 20 seconds, except those creating real machines |

A PR over budget says why or brings it back. Go's test cache does the skipping. Nothing slow or flaky blocks a PR: QEMU boots and soak tests run on a schedule, and a flaky test is quarantined the day it's seen. Unit tests start first, and other jobs are cancelled when they fail.

Decided and **open**:

- `make apply-contract` runs in the machines job when `rookery/provision/**` or plugin tasks change, and nightly. Pull requests run `engine-contract` and a machines-only e2e from a ready server fixture; the full `TestInstallOverSSH` runs nightly and on `main`.
- One machine image recipe: the apply image becomes a variant of `rookery/machine/image`, cached the same way. `TestApplyImage`, `make apply-image` and `rk4-*` go.
- The Go cache key drops `run_id`; `docs.yml` gets path filters; Sparrow's built desktop page is cached by commit; the Postgres service is defined once where the format allows.
- Makefile: `e2e-mesh` goes; `vale` has one definition.
- Docs: the CLI reference is generated by `rookery help --markdown` and checked. `extend/services.mdx` goes, the `ext.<id>` and `actions.json` text is fixed, and `extend/` is rewritten for `plugin.ts`. Legacy text goes: the issue template's Crow, `media.yml`'s history, `docs/AGENTS.md`'s missing scripts, phase-era comments, `rust-final:` references in code comments.

## 18. Open

### Build now

Decided 2026-11-29. Sparrow's many-facets work comes first, since the plugin model ships after it.

| Item | Section |
| --- | --- |
| Many facets in Sparrow, within the `make bench-hub` budgets | 13 |
| Plugin model: manifest, `plugin.ts` builders, tested sandbox, review of evaluated contributions, permissions, upgrades, uninstall rules, one stored record, built-ins in one folder | 10 |
| Every contribution a Sparrow type, with `rookery.ui.*` and `rookery.data.*` | 10 |
| Server code on `rk.facet` and `rk.jobs.handle`; `Workers` goes | 10 |
| Generated TypeScript types; internal interfaces in `interfaces/`; unimplemented SDK APIs go | 4, 10 |
| Provisioners on Sparrow, `prov.<plugin>.<type>`, no registry, `rookery.machines` | 11 |
| `Host.update`; built-in `Actions` go; rookeryd's own state; host services, `Secrets`, `Registries`, `Channel`, `Host.screenshot` go | 8 |
| `Hosts.remove`, `update`, `watch`; dead `rookery.hosts@1` methods go; the handler check | 4, 8 |
| One `server.json` | 15 |
| One module list, one `serve.Options` constructor, one `api.Actor`, one `sval`, one dialer, `hubctl.BuiltinGrants`, host status as a loop | 4 |
| CLI addressing, one `K=V` parser, `--json` from the schema | 14, 15 |
| Console forms, plugin views, `Hosts.watch`, streamed output | 14 |
| In-process `hubserver` OIDC test | 17 |
| CI layout, one image recipe, Makefile, docs | 17 |

### Build later

| Item | Why it waits |
| --- | --- |
| `ops` certificates | Needed for SSH over the mesh |
| SSH limited to `rookery_ssh_from` | Break-glass hardening |
| A rekey command | The key id is ready for it |
| Mesh CA rotation (`Ca.rotate`) | Removed from `rookery.mesh@1` until it is built |
| Plugin folders written from the database at takeover | Today only the server that installed a plugin has its folder |
| Blob storage a standby can share | Blobs are a local directory |
| `rookery server uninstall` | Deferred |
| The mesh TLS CA in the user's trust store | The CLI and the SOCKS5 proxy cover it |
| A lighthouse on its own host | The control host serves |
| Docker containers with their own Nebula identity | A Compose sidecar first |
| A public `/connect` web edge | A hub listener when wanted |
| Signed commits for git sources | If wanted |
| Sparrow: credit growth, a `sparrow.doc` annotation, error-detail types counted as reachable, a fuller `node.FacetBuilder`, a CBOR diagnostic writer | Nothing blocks on them |
| Removing the VM image's `create_only` | Once Incus 7.5.x is gone |

### Dropped

`local` and `connector` host types; `ext.<id>` nodes and remote Incus over HTTPS; plugins as nodes or in other languages; host services, `actions.json`, and the `Secrets`, `Registries` and `Channel` host services; `rookery server upgrade`; `server install --node` and `--answers`; Hatchery's signatures and `--min-age`; Parrot (herdr core replaces it); `make e2e-mesh`; the separate apply image.

### Open question: host types

The types are `managed`, `node` and `workstation`, and "node" collides with Sparrow's node, which every host is. **Recommendation:** rename the type to `engine`, or let features require capabilities (what the host can run) instead of types. The second is simpler if it doesn't push type checks into every feature.
