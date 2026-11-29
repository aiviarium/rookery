# Folding Crow into Rookery

Status: superseded by `sparrow-rewrite.md` (2026-11-29) where they disagree. Its decisions about the platform's behaviour still hold.

Rookery becomes the one server product. It takes almost all of Crow: the kernel, store, protocols, plugin system, SDKs, and everything that serves the frontend and talks to it. Rookery's hosts are the environments, with no layer around them. It runs as a server on Postgres. The Crow repository keeps only the frontend application code. The `rookery` command line and the terminal screens become clients of the merged API.

How to read this document:

| Mark | Meaning |
| --- | --- |
| **Decided** | The owner has decided it. Not reopened here |
| **Proposal** | Suggested here, with reasons. The owner decides |
| (inferred) | My reading of the code or docs. No repository says it outright |
| (not verified) | I could not check it. Listed again at the end |

Paths start with the repository name where it is not obvious: `rookery/…`, `crow/…`, `hatchery/…`, `parrot/…`.

## 1. Decisions

1. **Almost a full merge into Rookery.** Most of Crow moves into the Rookery repository and product, including what makes the frontend work and how it communicates: serving the shell and plugin client halves, `@crow/embed`, the WebSocket protocol and its client side, `@crow/sdk`, the extension host, `crow-connector` and the desktop connection protocol, the SDKs and the proto. The Crow repository keeps only frontend application code: the shell's UI, `ui/`, `design/` and the desktop app's UI. Where the product plugins live is still a proposal (section 9).
2. **Crow's implementation wins in shared areas:** transport and client API (JSON-RPC over WebSocket, `crow.v1` gRPC), store, messaging, kv, jobs, auth, secrets, the plugin system and the SDKs. Rookery contributes what Crow lacks: its hosts, `rookeryd`, keys, links, tailnet, applying features, provisioning.
3. **Rookery is the environment system.** Crow's environments are Rookery hosts. Rookery is not a provider beside `connector` and `local`, and it is not wrapped behind Crow's `Environment` trait or the `crow.env.v1` provider contract. `local` and `connector` become types of Rookery host. Machines from elsewhere enter as Rookery hosts.
4. **Postgres only.** SQLite goes. The reasons are Crow's raw SQL for plugins (`crow/docs/data.md`, "Raw SQL"), the dialect differences and SQLite's smaller feature set. One database, which may be a remote managed one, with Crow's leader lock and warm standby (`crow/docs/platform-split.md`, "Availability").
5. **Provisioning is a small core part.** What goes beyond it becomes plugins or views in Crow's frontend.
6. **Server mode is the normal mode.** The in-process server (`rookery/crates/rookery/src/local/serve/here.rs`) and the SQLite backend go. The client split stays, so tools and the command line work against a server.
7. **Linux first.** The server, `rookeryd` and every host type have to work properly on Linux, and every phase's "done" is measured there. `rookeryd` and the host side of the connector on macOS and Windows are best effort: nothing in the design may rule them out, but they are not built first. The `rookery` client keeps building on macOS and Windows as it does today.
8. **One plugin system, and it is Rookery's.** Crow is the frontend, not a plugin runtime. A plugin is a Rookery plugin: one manifest that declares host features, provisioners, server and client halves, services, collections and everything else. The frontend shows what plugins contribute to it. The `rookery` target covers the server and the hosts alike. A package's `parrot` target is only for the agent part: Parrot's drivers and their data.

## 2. Where things stand

Sizes, counted on 2026-11-19 from the `.rs` files:

| Code | Lines without tests | Lines with tests |
| --- | --- | --- |
| Rookery, all crates | about 69,000 | about 93,000 in `src/` |
| `rookery` (CLI, `serve`) | 16,600 | 24,800 |
| `rookery-core` | 22,300 | 32,500 |
| `rookery-tui` + `rookery-page` | 18,000 | 22,700 |
| `rookeryd` + `box` | 6,600 | 7,000 |
| `rookery-api` | 5,300 | 6,100 |
| Provisioning in `rookery-core` (9 files, section 5) | 8,200 | 11,700 |
| `store/sqlite.rs` | 840 | 840 |
| Crow, 18 crates in `crates/` | not counted | 153,000 |
| `crow-store` | 23,500 in `src/` | 38,400 |
| Crow `packages/` (Rust) | not counted | 23,500 |

Facts that shape the plan:

- Crow no longer talks to berth from its kernel. `crow/plugins/fleet/provider` (3,400 lines of Rust on `berth-api`, pinned to `v0.6.0-rc.6`) is the only berth client. `crow-kernel-hosts` holds only `connector.rs`. A boundary rule (`no-berth` in `crow/scripts/check-boundaries.ts`) refuses the word in platform code.
- Crow's kernel puts every machine behind the `Environment` trait (`crow-kernel-env/src/env/mod.rs`), with three implementations: `local.rs`, `connector.rs` and `provider.rs` for the gRPC contract.
- Rookery's server reaches a host by starting a command, usually `ssh HOST rookeryd connect`, and speaking HTTP/1.1 over its pipes (`rookery-core/src/link.rs`, `rookeryd/src/main.rs`). The server opens every link. A host never dials the server. A profile's `access.link` already replaces SSH with any command.
- Rookery has four host types, `ssh`, `managed`, `node` and `workstation`, and one table of what each can do (`rookery-core/src/host_type.rs`).
- Rookery's `seal.rs` and Crow's `secrets.rs` both use XChaCha20-Poly1305 with a 32-byte key, and both read a key as 64 hex digits.
- Crow does not use Hatchery anywhere. Rookery and Parrot do.
- `parrot-term` has the same source file names as `crow-term`, so the overlap with Parrot is a copy, not a coincidence (section 11, item 12).
- The phases of `crow/docs/platform-split.md` are not all finished. Its status table marks phases 1, 2, 4, 5, 6, 7, 9 and 13 as in progress and 12 as partly done. Some of those rows list no open item, and the table disagrees with itself in places: `Jobs.Work` is open in the phase 1 row and merged in the phase 5 row. Agents are still in the kernel (`crow-kernel-agents`, 5,000 lines).

## 3. The end state

### What the merged Rookery is

| Part | From | What it is |
| --- | --- | --- |
| The server, `rookery serve` | Crow's kernel (`crow-kernel*`, `crow-store`, `crow-proto*`) | Connections, auth, data, jobs, leases, topics, secrets, plugins, app services, terminals, the gRPC surface. It serves the shell and the plugins' client halves |
| The host core | `rookery-core`, with what Crow's `crow-kernel-env` and `crow-kernel-hosts` did above the trait | Hosts, which are the environments: links, keys, tailnet, applying features, the provisioning core. Inside the server |
| The extension host | `crow/host` (Bun) | Runs plugins' TypeScript host halves and bundles and serves client halves |
| `rookeryd`, `box` | Rookery | On every host, as today. No database |
| The connector | `crow/crates/crow-connector`, `crow-proto/src/connector.rs` | A user's own machine as a Rookery host. The desktop app embeds it |
| `rookery` | Rookery | The command line and terminal screens, a client on Linux, macOS and Windows |
| The plugin and client API | `crow/sdk` (`@crow/sdk`), `crow/packages/embed`, the client side of the WebSocket protocol | What plugins, embedded pages and the shell are written against |
| Service SDKs | `crow/sdks`, `crow/proto`, `crow/crates/crow-gen`, `crow/api` | Rust, C#, Python, JVM and TypeScript, the conformance suite, the API report |
| Independent packages | `crow/packages` | `crow-oidc`, `crow-filter`, and the terminal and model packages until the Parrot question is settled |
| Host feature plugins | `rookery/plugins/rookery` | `backup`, `docker`, `github`, `incus`, `unity`, as Hatchery packages |
| Test and deployment support | `crow/examples`, `crow/e2e` (harness and fixture plugins), `crow/deploy`, `crow/scripts` | Fixture plugins, compose files, the boundary check, the CI planners |

### What stays in the Crow repository

**Decided:** only frontend application code.

| Stays | Note |
| --- | --- |
| The shell's UI (`shell/`): views, chrome, admin, settings, the phone layout | Its connection code moves. `shell/src/rpc.ts` is the WebSocket client today. Which other files are protocol and which are UI has to be mapped file by file (inferred) |
| `ui/` (`@crow/ui`, the gallery) and `design/` | |
| The desktop app's UI (`desktop/ui`, and the window, tray and notification code in `desktop/src-tauri`) | The connector and the sign-in exchange come from Rookery as a crate. Where the line runs inside `src-tauri` is inferred |
| Product plugins (`plugins/`) | Proposal, section 9 |

The two repositories then need each other's output. Crow builds against `@crow/sdk` and the client package from Rookery. A Rookery server needs a built shell to serve. The proposal is that the shell is published as a package the server installs, like a plugin (section 11, item 17).

### What runs where

| Place | Runs | State it holds |
| --- | --- | --- |
| Server | `rookery serve` (one active, optionally one standby), the extension host, app services, Ansible and provisioner programs as job children | Nothing of its own that matters. Key files and plugin folders are written from the database |
| Database | Postgres, local or managed | Everything: schema `crow`, plugin schemas `p_`, `v_`, `x_` |
| Blob store | The data volume or an S3-compatible store (`CROW_BLOBS`) | Recordings, uploads, eggs (section 9) |
| Host | `rookeryd`, `box`, sessions, the agent CLIs, later Parrot's runtime and drivers | Its JSON files (`rookeryd.json`, `actions.json`, `services.json`, `channels.json`, `applied.json`, `profile.json`), session records and logs, channel message files |
| A user's own machine | The connector, in the desktop app or headless | Its sessions and their recent output |
| Client | `rookery` (CLI and screens), the shell in a browser or the desktop app, scripts over `POST /rpc`, services over `crow.v1` | A server address and a token |

## 4. Overlapping areas

Each table says what both sides have today, which survives, and the work.

### Store

| | |
| --- | --- |
| Rookery today | `rookery-core/src/store/`: five generic tables (`state`, `messages`, `cursors`, `kv`, `jobs`), on SQLite (`sqlite.rs`, `rusqlite` bundled) or Postgres (`postgres.rs`, the synchronous `postgres` 0.19 crate with `tokio-postgres-rustls`). Migrations are an array of SQL strings with a `schema_version` table |
| Crow today | `crow-store`: `sqlx` 0.8, schema `crow`, 42 timestamped migration files in `crates/crow-store/migrations/`, plugin collections in `p_<plugin>`, raw SQL schemas, a throwaway database per test |
| Survives | Crow's store, whole. From Rookery: the data, and `store copy` as the model for the import |
| Work | New migrations for the host tables (section 6). Port every reader of `store::kind::*` to typed store functions. Remove `sqlite.rs`, `postgres.rs`, `suite.rs` and the two database crates after the import release. Move to `sqlx` 0.9 if wanted: Crow stayed on 0.8 for its MSRV of 1.88, and Rookery is on 1.95 |

### Messaging

| | |
| --- | --- |
| Rookery today | Hosts' channels are files on the host (`rookeryd/src/channel.rs`). The server follows each host from a stored cursor and keeps messages in `messages` (`serve/mod.rs`, `take_in`). An in-memory broadcast carries events to listeners (`Event` in `serve/mod.rs`). `events.follow` cannot be resumed |
| Crow today | Four kinds: `events` (at most once), jobs, the change feed, durable topics (`crow.topic_messages`, `crow.topic_cursors`, dead letters). Notifications per user in `crow.notifications` |
| Survives | Crow's four kinds. The host-side channel stays in `rookeryd`. The take-in survives as a leader-only task of the host core |
| Work | Each taken-in message is written to a host message table and published on a durable topic in the same transaction, so plugins consume it with a cursor. The in-memory `Event` enum becomes Crow events and change-feed rows. The inbox (`inbox.*`, messages with `keep` and `done`) maps to rows of that table, with a notification to the host's managers (inferred mapping, to confirm) |

### Key-value

| | |
| --- | --- |
| Rookery today | `kv`: namespace, key, text value up to 64 KiB, a revision, conditional writes (`Error::Conflict`), `kv.follow` |
| Crow today | `crow.kv`: per plugin, scopes global, user, space and user-in-space, `jsonb` up to 1 MiB. No revision column and no conditional write (none found in `crow-store/src/storage.rs`) |
| Survives | Crow's table and scopes |
| Work | Add `revision` and a conditional set to Crow's storage as a general capability, in JSON-RPC, `crow.v1.Storage` and the SDKs. Import namespaces as global entries under the host core's owner id. `box` on a host keeps reaching kv through the server |

### Jobs

| | |
| --- | --- |
| Rookery today | `runner.rs` runs three executors in the server process: a function (apply, roll-out, provisioning), a program (Ansible, a provisioner) and a host action as a session. Records are in `jobs`. The list of running jobs, the stop handles and the process groups are in memory. A subject's lock is a `flock` file. Output is a file under the jobs folder with secrets masked |
| Crow today | `crow-kernel-jobs`: `crow.jobs` and `crow.job_attempts`, claims with `FOR UPDATE SKIP LOCKED`, retries with backoff, cancel, schedules, webhooks, output as log items under `job://<id>`. A job is handled by a plugin's host half (`pool.rs`) or by a service that pulls it (`workers.rs`) |
| Survives | Crow's records, queue, log, cancel, follow and schedules. Rookery's executors survive as handlers |
| Work | Crow has no handler that runs inside the kernel (inferred from `pool.rs` and `workers.rs`). Add one: the host core registers `hosts.apply`, `hosts.provision`, `hosts.act` and the rest as kernel workers. Map the subject lock to a lease, the token to `dedupe_key`, the output file to the job log (masking stays in the executor), the exit code to `result`. Applies get `max_attempts` 1 (section 8) |

### Auth and roles

| | |
| --- | --- |
| Rookery today | `serve/auth.rs`: the server's own token, which may do everything, or a JWT of a trusted OAuth issuer whose claim names `rookery:view`, `rookery:operate` or `rookery:admin`. No users. A setup key hands out the token (`setup_key.rs`). A caller on the local socket is an admin. Each operation names its role in `rookery-api/src/ops.rs` |
| Crow today | OIDC sign-in through `crow-oidc`, a row per user, device sessions, access tokens (`crow_pat_…`), service-account JWTs, agent session tokens, local accounts with one-time links (`docs/apps.md`). Org roles `admin` and `member`. Grants of `view`, `use`, `manage` on any resource, with inheritance |
| Survives | Crow's users, credentials and grants. From Rookery: the local socket, and the setup key as the way a command line gets its first token |
| Work | Give every host operation a level on `env://HOST` or the admin role. `crow/plugins/fleet/provider/src/ops.rs` already has this table for berth 0.6: `view` to `view`, `operate` to `manage`, `admin` to a Crow admin. Map the role claim to groups bound to claim values. Section 7 has the command line's sign-in |

### Secrets

| | |
| --- | --- |
| Rookery today | `seal.rs`: XChaCha20-Poly1305, a header of `berth1`, an 8-byte key id and the nonce, the key in a private file, associated data per value. Sealing is optional. `rookery server store encrypt`, `rekey` and `decrypt` change it. Secrets are rows of `state` |
| Crow today | `crow-store/src/secrets.rs`: the same cipher, nonce and ciphertext in columns of `crow.secrets`, associated data that binds a value to its row, the key from `CROW_SECRET_KEY`. Connections keep their credentials sealed the same way. No key id and no rekey command (none found) |
| Survives | Crow's table and row binding. From Rookery: the key file as a source of the key, the key id, and the rekey command |
| Work | Add a `key_id` column and a rekey command to Crow's secrets. Accept the key from a file as well as the environment. Decide whether a server may run with no key (Rookery allows it, raw SQL in Crow refuses it) |

### Client API and transport

| | |
| --- | --- |
| Rookery today | About 130 operations in `rookery-api/src/ops.rs`, each an HTTP route and a frame on the portal WebSocket `/v1/portal`, with windows and credit on streams. OpenAPI and AsyncAPI documents in `docs/openapi/`. A Unix socket for the local user. The in-process server `here.rs` |
| Crow today | JSON-RPC 2.0 over `/ws` with binary stream channels and credit, `POST /rpc`, `crow.v1` gRPC on the same port, `/mcp`, `/hooks`, `/healthz`. Wire types in `crow-proto`, exported to TypeScript. The browser side of `/ws` is in the shell (`shell/src/rpc.ts`). An API report in `api/` |
| Survives | Crow's transports and types, both ends of them. `rookeryd`'s own API stays as the protocol between server and host |
| Work | Host operations become JSON-RPC methods under `hosts.*` and the existing `env.*` and `terminals.*`. `rookery-api` shrinks to the host protocol and the profile types. The server's routes, its portal and `here.rs` go. The shell's connection code becomes a client package in Rookery. Section 7 covers the clients |

### Plugins and packaging

| | |
| --- | --- |
| Rookery today | A plugin is a Hatchery package with a `rookery` target: `rookery/rookery.json` (features with Ansible tasks and actions, provisioners) checked against `schemas/rookery-plugin.schema.json`, and a guide. Installed through the `hatchery` library (`eggs.rs`) into `plugins/` with `eggs.lock`. The store keeps what rebuilds the folder (`plugin_state.rs`) |
| Crow today | A plugin is a folder with `plugin.json`, a host half, a client half, services, migrations and an interface file. Packed as `.crowplugin`, served from a static registry (`<id>/index.json`), locked in `plugins.lock`, signed with Ed25519, installed by `crow plugin add` or Admin → Plugins |
| Survives | One plugin system in Rookery (decision 8). It takes Crow's manifest, contributions, services, interfaces and SDKs, and adds Rookery's host features and provisioners as contribution types. Hatchery as the container and registry format (section 9) |
| Work | Section 9 |

### Terminals

| | |
| --- | --- |
| Rookery today | Sessions live in `rookeryd` (`sessions.rs`, `transcript.rs`, `rookery-pty`), which keeps each screen with the `vt100` crate. The terminal screens draw with the same crate (`rookery-tui/src/screen.rs`) |
| Crow today | `crow-term` (emulator on `alacritty_terminal`, recordings) and `crow-tui`, with the kernel's sessions, viewers, size rule, re-attach and recordings as blobs in `crow-kernel-env/src/terminals/` |
| Survives | Crow's kernel terminals, attached to Rookery's sessions. `rookeryd` sessions as the host side |
| Work | The kernel's terminals call `sessions.*` on a host's link, with no trait in between. `crow/docs/berth.md` lists limits of berth 0.6 that Crow works around: input frames arrive unordered, sessions are lost when the controller restarts, the transcript is 16 MB in memory. With both sides in one repository these get fixed in `rookeryd` and the workarounds go. Whether today's `rookeryd` still has each limit is not verified |

### Environments

| | |
| --- | --- |
| Rookery today | Saved hosts with a profile and a type (`host_type.rs`), reached through links. `rookery serve --simulate` for tests |
| Crow today | The `Environment` trait and registry (`crow.environments`, `env://NAME`, grants), the kinds `local` and `connector`, the provider contract `crow.env.v1` with its fake provider and ten conformance scenarios |
| Survives | Rookery's host model, as the only model. From Crow: ownership and grants on `env://NAME`, and everything the kernel did above the trait. The trait, `EnvKind` and the provider contract do not survive |
| Work | Section 5 |

## 5. Rookery is the environment system

**Decided.** An environment is a Rookery host. Nothing abstracts around Rookery: the `Environment` trait goes, and the kernel's code calls the host core. Rookery's host model gains features where Crow needs them. It is not adapted to a second model.

### What attaches to hosts

| Crow's kernel does today | Code | After |
| --- | --- | --- |
| Ownership, grants and sharing on `env://NAME` | `crow.environments`, `crow-store/src/environments.rs`, `grants.rs` | `env://NAME` names a Rookery host. Rookery had no users and no access per host, so this is new for its hosts |
| Terminals: emulation, recording, TUI trees, viewers, the size rule, re-attach | `crow-kernel-env/src/terminals/` | The same code on `sessions.*` of the host's link |
| Processes and files (`env.exec`, `env.process`, `env.readFile`, `env.writeFile`) | `crow-kernel-env/src/process/`, `fs/` | Process sessions and `files.*` |
| The port and desktop proxies | `env/proxy.rs`, `env/vnc.rs` | `ports.connect` |
| Checkouts | `env/checkouts.rs` | `git` as process sessions, as today |
| Capability checks | `EnvSupports` in `crow-proto/src/env.rs` | Computed from `host_type::Capability` and from what the host is seen to be |
| The trait, `EnvKind`, `ProviderEnvironment`, `into_any` | `env/mod.rs`, `env/provider.rs` | Removed. `EnvKind` becomes `HostType` |

### `local` and `connector` as host types

| Type | In Crow today | What it needs from Rookery's host model |
| --- | --- | --- |
| `local`, the server's own machine | `env/local.rs`: local PTYs, child processes, files under the data folder. Only with `crow dev`, in tests or with `CROW_LOCAL_ENV=1`. Nothing on it outlives the kernel | A host whose link is a command with no SSH, which `access.link` already allows. The server starts a `rookeryd --single DIR` for it, as `simulate.rs` does for each of its hosts. Its sessions then outlive the server, which they do not today |
| `connector`, a user's own machine | `crow-kernel-hosts/src/connector.rs` and `crow-connector`: the machine dials `GET /connector` with the user's token. Sessions live in the connector, with 16 MiB of output each. The owner sets file roots, an allow-list and a prompt, and has a kill switch | A host whose link the machine opens itself. Five things, below |

What the connector type asks of the host model:

1. **An inbound link.** `LinkSpec` in `link.rs` is always a program the server starts. It needs a second kind: a connection the machine opened, which the server then uses as that host's link.
2. **The host protocol in the connector.** The connector speaks its own JSON-RPC today (`crow-proto/src/connector.rs`). Either the connector serves the host protocol's session, file and port operations, or the host core speaks both. One protocol is the recommendation (section 11, item 4). The connector implements it in `crow-connector`, not by embedding `rookeryd`, so it does not depend on `rookeryd` building elsewhere. Linux comes first (decision 7). `crow-connector` already keeps its Unix-only code behind `cfg(unix)`, and the host protocol must keep to the same rule: no Unix sockets, `libc` types or Linux paths in its wire types, so macOS and Windows stay possible later.
3. **A host that belongs to one person.** No grant for everyone, and the owner's allow-list and prompt as the host's own say on a caller (`admit` in the trait today).
4. **A host that appears by saying hello,** not by a saved profile. It has no profile to apply.
5. **File roots the machine names,** where a managed host has the roots in `rookeryd.json`.

What this means for `host_type.rs`:

- `HostType` (in `rookery-api/src/types.rs`) gains `Local` and `Connector`.
- `Capability::Ssh` is true for every type today. It is false for the two new ones.
- `Sessions` is allowed for both. `InstallController`, `Actions`, `Secrets`, `Plugins`, `Apply`, `Seed` and `Desktop` are not.
- `Sessions` covers sessions, the channel, files, units, logs and processes in one. A connector has files only inside its roots and no units or logs. Either the capability is split, or the host goes on answering 501 for what it lacks, as a single-user `rookeryd` does for units (per `crow/docs/berth.md`, for berth 0.6).
- `Refusal.raise` names the action that raises a host's type. The two new types have none.
- `check` stays the one question every client asks.

### Machines from elsewhere

They enter the Rookery way. A provisioner of a plugin makes the machine (`rookery.json`, `provision.rs`), or an existing machine is added as a host and gets the controller or an apply. Someone with a machine system of their own writes a provisioner plugin.

**Recommendation:** drop the external provider contract. Its only real implementer was the fleet plugin's service for berth, which the merge removes. What is left is a proto surface, a wrapper and a fake that exist for each other (inferred).

| Today in Crow | After |
| --- | --- |
| `proto/crow/env/v1/provider.proto`, `env/provider.rs`, `contributes.environmentProviders` in the manifest | Removed |
| `plugins/fleet/provider` and its `berth-api` dependency | Removed. The fleet views stay and call `hosts.*`, `env.*` and `terminals.*` |
| `examples/env-fake` | Removed. Hosts of `rookery serve --simulate` (a single-user `rookeryd` each, with a small shell) and plain `rookeryd --single` hosts take its place. Neither needs Docker. Its fault injection (`control`) becomes a test link the test can cut, as `tests/kernel/connector.rs` does with a TCP proxy |
| `sdks/conformance/scenarios/env/` (ten scenarios), `--test env_conformance`, `tests/kernel/env_provider.rs` | Rewritten as kernel tests against Rookery hosts, with the same subjects: hosts added, renamed and removed, terminal input, resize and resume, re-attach after a cut and across a server restart, process input, signals and dropped output, files with compare-and-swap and limits, large writes, port forwarding, a refused caller. The steps that dial a provider's gRPC go |
| `tests/kernel/environments.rs`, `terminals.rs`, `connector.rs` | Kept, pointed at hosts |
| `docs/env-providers.md`, "Environment providers" in `platform-split.md`, the `deploy` capability and the `provider` placement of app services | Removed, or rewritten around hosts. Placing an app service on a host follows the resources decision below |
| `scripts/measure-term-echo.ts` | Kept. It then compares a local host with one over SSH |

Crow's boundary rules after this: `no-berth` goes with the provider service. "Platform code never names a plugin" stays as it is, because hosts are platform code.

### Where each piece lands

Crate names are a suggestion.

| Piece | Today | Lands |
| --- | --- | --- |
| Hosts, types, profiles | `rookery-core/src/host.rs`, `host_type.rs`, `profiles.rs` | One host crate that also takes `crow-kernel-env` and `crow-kernel-hosts` |
| Links | `link.rs`, the client in `rookery-api` | The same crate, with the inbound kind. Leader only |
| Keys | `keys/` (ring, known hosts, askpass, refusals), `kept.rs` | A `keys` module. Rows sealed in the store, files written from them on the leader |
| Tailnet | `tailnet.rs` | A module. The API key is a sealed secret, the device a column of the host |
| Applying features | `apply.rs`, `plugins.rs`, `node.rs`, `provision/ansible` | The kernel job `hosts.apply` |
| Provisioning core | `provision.rs`, `seed.rs`, the machine part of `resource.rs` and `provisioner.rs` | Kernel jobs and two tables |
| Runner | `runner.rs` | Its executors become job handlers. Its bookkeeping is replaced by Crow's jobs |
| Plugins through Hatchery | `eggs.rs`, `builtin.rs`, `plugin_state.rs` | The kernel's one package installer (section 9) |

### The provisioning core

**Decided:** small and bare. **Proposal** for the cut:

| In the core | Why |
| --- | --- |
| A host's profile, type and access | Nothing works without them |
| First contact, installing the controller, key rotation | The link depends on them |
| Apply: the Ansible run with the installed features | It is what makes a host |
| Create, start, stop and remove one machine per host through a provisioner | The shortest path from nothing to a host |
| The cloud-init seed for a new machine (`seed.rs`) | A machine cannot join without it |

| Outside the core | Becomes |
| --- | --- |
| Roll-outs (`rollout.rs`) | A plugin job that calls `hosts.apply` in order, or a schedule |
| Resources that are not machines, their specifications and pages (`resource.rs`, parts of `provisioner.rs`) | A plugin with collections. The `docker` plugin's Compose deployments and the placement of Crow's app services on a host are the same question and should be settled together |
| Adopting a host from its kept profile (`kept_profile.rs`) | A command of the client that calls the core |
| Registries for hosts (`registry.rs`) | Connections of a declared type, read by the apply |
| The server's own image and deploy (`server_image.rs`, `local/deploy.rs`), USB and ISO building (`provision/bin/rookery.py`) | Recipes and client commands, as they need the local machine anyway |
| The simulated world (`simulate.rs`) | Test support, now also for the kernel's own tests |
| Set-up flows and catalogue (`serve/setup.rs`, `rookery-tui/src/setup.rs`, `flow.rs`) | Client code and frontend views over core methods |

The nine provisioning files are about 8,200 lines without tests. The cut above would leave roughly a third of that in the core (inferred from file sizes, not measured by function).

## 6. Data

### The merged schema

Crow's schema `crow` stays. The host core adds tables through numbered migrations in `crow-store/migrations/`. A sketch, to be settled in review:

| Table | Holds | Replaces |
| --- | --- | --- |
| `crow.hosts` | Id, name, type, profile (`jsonb`), owner, state, tailnet device | Rookery's `state` kinds `profile` and `tailnet`, and Crow's `crow.environments` with its `provider` and `provider_key` columns (one table or two: section 11, item 16) |
| `crow.host_access` | Host keys seen, keys the host trusts | `state` kind `access` |
| `crow.host_keys` | The key ring, sealed | `state` kind `key` |
| `crow.provisioners` | Entries and their settings | `provisioner`, `provisioner-entry` |
| `crow.resources` | Machines made for hosts | `resource`, `spec` (for machines) |
| `crow.host_messages`, `crow.host_cursors` | Taken-in channel messages and the cursor per host | `messages`, `cursors` |
| `crow.secrets` (exists) | Secrets, host credentials, the tailnet API key | `secret`, `credentials` |
| `crow.settings` (exists) | Settings of the installation | `setting` |
| `crow.connections` (exists) | Registries with their logins | `registry` |
| `crow.kv` (exists, plus `revision`) | Key-value entries | `kv` |
| `crow.jobs`, `crow.log_items` (exist) | Job records and output | `jobs` and the output files |
| Package state (section 9) | `hatchery.kdl`, `eggs.lock`, `seen.toml`, uploaded eggs as blobs | `state` kind `plugin` |

`crow.terminals` keeps pointing at its host. Not carried: the `token` kind (the server token and setup key, replaced by access tokens, section 7). The kinds `mirror` and `meta` have no reader outside tests that I found, so they are dropped unless one turns up.

### One sealing scheme

Crow's: nonce and ciphertext in columns, associated data that names the row, one deployment key. Added from Rookery: a key id per row and a rekey command. A Rookery key file holds 64 hex digits, which `SecretKey::parse` in `crow-store/src/secrets.rs` reads as it is, so an installation keeps its key and only the storage format changes.

### The one-time import

`rookery server store copy` already copies a whole store between SQLite and Postgres (`rookery/crates/rookery/src/local/store_command.rs`). The import is built the same way.

1. The last release before the merge is the bridge. It opens any older store and migrates it in place, as today (`keep_before_converting` keeps a copy of a SQLite file first).
2. The first merged release carries `rookery server import --from FILE | postgres://…`. It reads the old five tables with read-only copies of `sqlite.rs` and `postgres.rs`, kept behind a feature for that purpose.
3. It writes the new tables in one transaction on an empty merged database. A second run on a database that already has hosts refuses.
4. Sealed values are opened with the old key file and sealed again in Crow's format under the same key. An unsealed store imports as it is, and the command says that a key is needed before raw SQL or connections work.
5. Job output files are read into the job log up to the retention (90 days by default, `RETENTION_DAYS`). Older jobs are left out.
6. It ends by printing counts per table and what it skipped. The old store is not touched.

For a store already on Postgres the source and target are different databases or different schemas of one. The old tables are created without a schema name, so they sit in the connection's default schema, normally `public`. The new ones are in `crow`. Both could then share one database (inferred from the two sets of `CREATE TABLE`, to test).

berth installations: Rookery's sealed-value header is still `berth1` and its migrations start from the first schema, so I expect a berth 0.6 store to open in the bridge release and then import like any other. The berth repository is not on this machine, so the store location, the settings names and the step from berth to Rookery are not verified.

A Crow deployment keeps its database and gets the host tables by migration. Its hosts come from importing the store of the berth server it used. Each row of `crow.environments` that the fleet provider made is joined to its imported host by `provider_key`, which is berth's host id, or by name, so owners and grants stay (inferred from `docs/env-providers.md`). Rows of kind `connector` and `local` become hosts of those types.

## 7. Clients

**Decided:** the client split stays, and the client side of the protocol lives in Rookery. **Proposal** for how:

| Topic | Plan |
| --- | --- |
| Types | The command line and the screens are Rust, so they use `crow-proto` directly. The TypeScript types stay generated from it. Nothing is written by hand twice |
| A Rust client | A small crate over `/ws` and `POST /rpc`: connect, call, follow, streams with credit. It replaces `rookery-api/src/client.rs` and `portal.rs` on the client side and `rookery-page/src/net.rs`. Crow has no such crate today: `sdks/rust` is the service SDK over gRPC (inferred) |
| A browser client | The connection code of the shell (`shell/src/rpc.ts` and what belongs with it) as a package beside `@crow/sdk`. The shell's UI imports it |
| The screens | `rookery-tui` and `rookery-page` keep their drawing code and change what they call. Screens for things that left the core call the plugin that took them, or go |
| Other systems | macOS and Windows stay client-only (`client_only.rs`). The client crate must not depend on the kernel crates |
| The server's own machine | The server keeps a Unix socket. A caller on it is the user the server runs as and gets an admin principal with no token, as `Access::local` does today. Actions that only make sense there (writing a USB drive) stay limited to it |

### Sign-in without a browser

| Caller | How |
| --- | --- |
| The command line on the server's machine | The socket. No token |
| The command line elsewhere, with a browser at hand | Crow's desktop flow as it is: `GET /auth/desktop` with a loopback redirect and PKCE, which gives a device session that shows in the list of devices |
| The command line with no browser | `rookery login URL` keeps its prompt. The setup key becomes one of Crow's one-time links (`docs/apps.md`, "Local accounts"), spent by the command line for a device session. Or a token from `--token-file` or `--token-stdin`, as today |
| Scripts | An access token (`crow_pat_…`) a user makes in settings or an admin makes on the server (`crow token --user`, to be `rookery server token`) |
| Other services | A service-account JWT from the identity provider, which Crow maps to `service:oidc:<subject>` |
| A connector | The user's device session or access token, as today |

A first install has no identity provider. The recommendation is local accounts by default and OIDC when an issuer is set (section 11, item 7).

### The operations table and `docs/openapi/`

| Today | After |
| --- | --- |
| `ops.rs` names every operation, its route and its role. A test fails when a route has no operation | The kernel's method registry is the table. Each `hosts.*` method declares the level it needs. A test fails for a method without one |
| `docs/openapi/rookery.*.json` (OpenAPI, AsyncAPI, operations of the server) | Removed. A method report generated from the registry joins Crow's API report (`api/`), checked in and compared in CI as the others are. That report does not exist yet in Crow for client methods (inferred from the files in `crow/api/`) |
| `docs/openapi/rookeryd.*.json` | Kept. They describe the host protocol |
| `docs/content/docs/api/serve` generated from the documents | Generated from the method report |
| Actions (`hosts.act`, `installation.act`, `provisioners.act`, `resources.act`) | `hosts.act` stays, as the way a host's and a feature's actions run. The others follow their subjects out of the core |

## 8. Availability

Crow's rule is that coordination state lives in tables, so a restarted or standby kernel takes over (`platform-split.md`, "Rules that hold throughout"). The leader lock is `crow/crates/crow-kernel/src/leader.rs`. What Rookery holds in memory today, and where it goes:

| State today | Where | After |
| --- | --- | --- |
| Running jobs and their stop handles | `Runner.running`, `Runner.stops` | Claims on `crow.jobs`. Cancel through the job's `cancel_requested` |
| A subject's lock | A `flock` file per subject | A lease in `crow.leases` |
| Job output | A file per job on the server's disk | Log items in the database |
| Child processes of a job (Ansible, a provisioner) | Process groups of the server | They die with the leader. The attempt is failed as interrupted. No automatic second run: an apply repeats only when someone asks |
| A host action that runs as a session | The session is on the host, the job copies its output | The job row records the session id and the offset. The new leader attaches again and goes on copying |
| Links the server opens | SSH child processes, four idle kept per host (`link.rs`) | Leader only. A standby opens none |
| Links a machine opens (connector hosts) | The kernel's `/connector` socket | A standby answers 503 on every path, so the machine keeps retrying and reaches the new leader |
| Channel followers | One task per host (`Serve.followers`) | Leader only, started at takeover from the stored cursor |
| Sudo passwords given at start | `Serve.passwords`, stored nowhere on purpose | Lost at takeover. The next job that needs one asks again |
| Reachability cache | `Watch.seen` | Rebuilt |
| Key files, known-hosts files, the plugin folder | Written from the store (`kept.rs`, `plugin_state.rs`) | Written by the new leader before it opens a link |

How a standby takes over host links:

1. It gets the leader lock and runs the start-up Crow already has.
2. It writes the key ring, the known-hosts files and the installed packages from the database and the blob store.
3. It marks every host offline, then dials each one it reaches by command. Hosts trust the ring's key, not the machine, so a standby with the same database can log in. It must reach the hosts: same tailnet, same routes.
4. It attaches again to sessions that outlived the old leader. Crow's terminals already do this for a connector and for the fleet provider's hosts.
5. It fails interrupted job attempts and resumes the followers.

Two things follow. The blob store has to be shared between leader and standby, so a two-machine set-up uses the S3 backend or a shared volume. And `rookery serve` today guards against a second server with a local `flock` only (`hold_lock` in `store/installation.rs`), which does not stop a second server on another machine; Crow's advisory lock does.

## 9. Plugins and packaging

**Decided** (decision 8): one plugin system, Rookery's. It is built from Crow's plugin code: manifest, contributions, activation, host halves in the extension host, client halves, services, interfaces and SDKs. Rookery's host features and provisioners become contribution types of the same manifest. **Proposal:** Hatchery is the container and the distribution, as it is for Rookery's plugins today.

### One plugin, one target

A Hatchery package carries one folder per tool (`hatchery/docs/concepts.md`, "Targets"). Rookery reads one of them:

| Target | Read by | Holds |
| --- | --- | --- |
| `rookery` | The Rookery server, and through it the hosts | `plugin.json`, the one manifest. For the server: the host half, the prebuilt client half, interface files, migrations, rules, app services. For hosts: host features with their Ansible tasks, host actions, plugin services and channels on `rookeryd`. The guide |
| `parrot` | Parrot's agent runtime on a host | Only the agent part: driver data and the driver binary per platform (`parrot/eggs/README.md`) |

The server installs `rookery` targets into one install folder with one `eggs.lock`. Their host parts reach hosts the way they do today: the apply runs their tasks over SSH, and USB and cloud-init installs carry them in the release archive. Only the `parrot` part needs the pinned eggs below. Parrot's eggs already carry `parrot` and `rookery` together: the `rookery` part installs the agent CLI on a host, the `parrot` part drives it.

### The manifest

`rookery.json` folds into `plugin.json`. **Proposal** for the shape:

| Today in `rookery.json` | In `plugin.json` |
| --- | --- |
| `features[]`: id, group, label, description, summary, commands, `tasks`, `actions[]` | `contributes.hostFeatures[]`, the same fields. Actions stay host actions: the controller lists them, `hosts.act` runs them |
| `provisioners[]` | `contributes.provisioners[]` |
| The feature's `extends` on an action (`sign-in:status`, `update`) | Unchanged, inside the action |

- The id and version come from `package.kdl`. `plugin.json` stops repeating them, or `pack` writes them in.
- Dependencies with ranges are declared once, in `plugin.json`, and `pack` writes them into the target's Hatchery dependencies.
- `schemas/rookery-plugin.schema.json` and Crow's manifest schema become one schema. `rookery plugin check` validates it.
- For one release the loader also reads an old `rookery.json` and treats it as a `plugin.json` with only host features and provisioners, so the five built-in packages and outside ones keep loading while they are converted.

| Crow today | On Hatchery |
| --- | --- |
| `<id>-<version>.crowplugin` | A base egg, with variant eggs for service binaries per platform |
| `<base>/<id>/index.json` registries, `CROW_PLUGIN_REGISTRIES` | Hatchery's static or git registries in `hatchery.kdl` |
| `plugins.lock` | `eggs.lock` |
| `;key=` Ed25519 on a registry | A registry `key`, also Ed25519 |
| `crow plugin pack`, `publish`, `add`, `update`, `remove` | Thin commands over the `hatchery` library, as `eggs.rs` is. The bundling step becomes the target's `build` command |
| `crow plugin check-interface` | Unchanged. It reads interface files, not archives |
| Dependencies with ranges in `plugin.json` | Written into the `rookery` target's dependencies at pack time, so there is one source and Hatchery resolves it |

New for Crow's plugins, because Hatchery does it: a minimum release age (three days by default for a registry read over the network) and withdrawals. Both need a look before the switch.

### What changes for Rookery's plugins

- Their features and provisioners move into `plugin.json` as contributions (above). The host core reads them from there.
- A plugin that wants views, server code or collections declares them in the same manifest. Nothing is added beside it.
- A feature's actions keep reaching users through `hosts.actions` and `hosts.act`. They are not Crow commands, because they run on a host and are listed by its controller.
- Provisioners stay commands the server runs. They are how a machine from elsewhere becomes a host (section 5), so they matter more than before, not less.
- The five packages in `rookery/plugins/rookery/` stay in the platform repository as the built-in registry (`builtin.rs`). They are host features with Ansible, tested by Rookery's end-to-end suite. The `docker` plugin's Compose deployments follow the resources decision in section 5.
- Crow's `github` plugin and Rookery's `github` package are different things with one id. With one plugin system they either merge into one plugin or one of them is renamed.

### Eggs for hosts

A host with the agent feature needs the `parrot` target of the same package, at the same version. The `rookery` target's host parts do not need this: the apply carries them. The proposal:

1. The server keeps a Hatchery store laid out as a static registry. It pulls from upstream registries only what it has pinned.
2. At apply the server sends pins: exact version and SHA-256 per package.
3. The host resolves variants with its own facts (`os`, `arch`) against those pins and installs. Hatchery does not hold back an install from a lock (`concepts.md`, "Minimum release age").

How the bytes reach the host needs design. The server opens the link to an applied host, so the host cannot fetch from the server on its own. The simplest way is that the apply writes the pinned eggs into a folder on the host and the host installs from that folder as a registry, which Hatchery reads as it is. A reverse channel over the link is the alternative. USB and cloud-init installs already carry plugin folders in the release archive (`provision/bin/rookery.py`) and would carry the pinned eggs the same way.

### Where Crow's product plugins live

**Proposal:** in the Crow repository, whole.

- A plugin is one package with one version and one interface. Splitting its host half from its client half across repositories would break that.
- Crow already builds plugins apart from the platform: their own workspace, a packed SDK, their own pipeline that takes the kernel as a binary (`CROW_BIN`). `platform-split.md` says moving `plugins/` out is "a file move plus pointing the SDK versions at released packages". Here the platform moves and the plugins stay, which is the same cut.
- Most of a product plugin is UI, and it is built on `@crow/ui`, which stays.
- Fixture plugins (`examples/`, `e2e/plugins/`, `host/test/fixtures/`) move with the platform, because the platform is tested with them.
- A plugin's Rust service (`ai`'s router) builds against the Rust SDK from the platform repository by version.

The case against: a plugin then depends on both repositories, `@crow/sdk` from one and `@crow/ui` from the other, and its pipeline needs a server binary from Rookery. The `fleet` plugin loses its service and becomes views over `hosts.*`, `env.*` and `terminals.*`. The `agents` plugin and the `agent-*` plugins wait for the Parrot decision.

## 10. Order of work

Both products stay usable: Rookery keeps shipping its current server until the merged one passes its end-to-end tests, and Crow keeps running against berth 0.6 through the fleet provider until Rookery's hosts replace it.

| Phase | Work | Done means |
| --- | --- | --- |
| 0. Ground | Rule on section 11, items 1 to 4. Raise Crow's MSRV to 1.95. Write down the merged manifest schema. Add kv revisions, the secret key id and rekey, and kernel job handlers to Crow, where they are general. In the Crow repository, separate the shell's connection code from its UI and the connector from the desktop app's UI, so the next phase moves folders and not lines | Crow's gate passes with the additions. A fixture job runs in the kernel with no host half. The shell builds with its connection code as a package of its own |
| 1. Move | Everything but the frontend application code moves into the Rookery repository with its history: crates, `proto/`, `sdks/`, `sdk/`, `host/`, `packages/`, `api/`, `examples/`, the e2e harness and fixture plugins, `deploy/`, `scripts/`. The kernel still builds as its own binary. Each repository takes the other's output as released artefacts: Crow the SDK, the client package and the server binary, Rookery a built shell | Crow's shell, gallery and plugin pipelines pass against artefacts from the Rookery repository. The platform's journeys pass in the Rookery repository with a pinned shell build. Rookery's own CI is unchanged and green |
| 2. Hosts are the environments | The host tables. The kernel's terminals, processes, files, proxies and checkouts on Rookery's links, for hosts the server reaches. Keys, tailnet, apply and the provisioning core as kernel jobs. `hosts.*` methods with levels. Ownership and grants on hosts. The fleet views switch over | The kernel's environment and terminal tests pass against `rookeryd --single` hosts and the hosts of `--simulate`. A full apply of `studio` and `forge` runs through the kernel. Terminal echo stays inside Crow's 5 ms budget. The fleet provider service and `berth-api` are gone |
| 3. One model | `local` and `connector` as host types, with the inbound link. The trait, `EnvKind`, the provider contract, the fake provider and the env scenarios removed, their subjects covered by the rewritten tests | `tests/kernel/connector.rs` passes with the connector as a Rookery host, including the cut link and the server restart. No `Environment` trait and no `crow.env.v1` in the tree. The desktop app on Linux works against the merged server. macOS and Windows connectors are best effort and do not hold the phase back |
| 4. Clients and import | The Rust client crate. The command line and screens on it. Sign-in for the command line. The method report. `rookery server import`. `rookery serve` starts the kernel | Rookery's end-to-end shards pass against the merged server on Postgres. A SQLite fixture and a Postgres fixture import and read back equal. The client builds for macOS and Windows |
| 5. Remove | `here.rs`, the old routes and portal of the server, `store/sqlite.rs`, `store/postgres.rs`, `docs/openapi/rookery.*`. `rookery-api` holds the host protocol only | No `rusqlite` or `postgres` crate in `Cargo.lock`. The first merged release is out with an upgrade guide |
| 6. Packaging | One manifest with host features and provisioners, plugins packed as Hatchery eggs, one install folder and lock, the commands over Hatchery, the shell as a package, the server's registry and pins for hosts | One plugin with a host feature, a view and a host half installs once and all three work. The five built-in packages load from `plugin.json`. A host installs a pinned `parrot` egg with no route to the internet |
| 7. Standby | The takeover of section 8, with tests that kill the leader during an apply, a host action and an open terminal | The standby serves within Crow's own failover behaviour, the terminal resumes, the host action's job completes, the apply is failed as interrupted, a connector finds the new leader |
| 8. Out of the core | Roll-outs, other resources, registries and set-up flows move to plugins and views | The core holds only what section 5 lists |

Phases 6, 7 and 8 do not depend on each other. Phase 2 can start before phase 1 ends if the kernel additions of phase 0 are in. Phase 3 can run beside phase 4.

## 11. Open decisions

Two earlier questions are now decisions: what moves with the kernel (decision 1) and how hosts relate to environments (decision 3).

| # | Question | Recommendation |
| --- | --- | --- |
| 1 | Names: `crow.v1`, the schema `crow`, `CROW_*` variables, crate names `crow-*`, the `@crow/` packages | Keep the wire, schema and package names. Five SDKs and a conformance suite are built on them, and a rename buys nothing a user sees. The binary is `rookery`. Read `ROOKERY_*` variables first and `CROW_*` as a fallback |
| 2 | Where Crow's product plugins live | The Crow repository, whole (section 9) |
| 3 | The external provider contract `crow.env.v1` | Drop it, with its fake and scenarios (section 5) |
| 4 | The connector's protocol | The connector serves the host protocol over an inbound link, so the host core speaks one protocol. Its own JSON-RPC goes |
| 5 | The cut of the provisioning core | The two tables in section 5 |
| 6 | Bun on the server | Not required for a base install. The kernel has a switch to run without the extension host (`host` in its config, set by `crow test-env --no-host`). Today the extension host also serves plugins' prebuilt client halves (`crow/docs/plugins.md`, "Packages and registry"), so a server without Bun needs the kernel to serve those itself. Whether a production start exposes the switch today is not verified |
| 7 | Sign-in on a fresh install | Local accounts until an issuer is configured. In Crow they are the default only in app mode, and `architecture.md` calls them the one exception to "OIDC only", for a standalone app server. `CROW_AUTH=local` selects them elsewhere. This makes the exception the default for a new server |
| 8 | Who owns imported hosts, and their first grant | The importing admin owns them. No `everyone: use` grant on import, unlike Crow's default for a new environment, since Rookery had no such access |
| 9 | Old role claims (`rookery:view`, `operate`, `admin`) | Import them as three groups bound to those claim values, with grants that match. An installation that used only the server token gets one admin |
| 10 | The server token | Not carried over. The import prints how to make an access token |
| 11 | The host protocol itself: HTTP/1.1 over a pipe, or JSON-RPC as the connector has | Keep it for the merge. Item 4 puts the connector on it. Revisit when the session limits in `rookeryd` are fixed |
| 12 | Parrot: `crow-term`, `crow-tui`, `crow-models` and the agent plugins against `parrot-term`, `parrot-tui`, `parrot-models` and the driver eggs | Out of scope here. Do not move agents out of Crow's kernel until it is settled, since both would move the same code |
| 13 | Hatchery's minimum release age and withdrawals for Crow plugins | Keep both on, with first-party registries signed so their publish times count |
| 14 | A server with no secret key | Allow it, as Rookery does, and refuse only the features that need one |
| 15 | `sqlx` 0.8 or 0.9 | Move to 0.9 in phase 0, once the MSRV allows it |
| 16 | One table for hosts, or `crow.hosts` beside `crow.environments` | One. Two tables for one thing is the layer the decision removes. `env://NAME` stays the URI |
| 17 | How a built shell reaches a server | As a versioned package the server installs and serves, pinned by the release. Today the image is built with the shell inside, which one repository made easy |
| 18 | The split inside `desktop/src-tauri` | Sign-in exchange and connector in a crate from Rookery. Window, tray, notifications, updates and `desktop/ui` stay |

## 12. Risks

| Risk | Why it is real | What limits it |
| --- | --- | --- |
| A first install gets heavier | Today it is one static binary and a SQLite file. After, it needs Postgres, and Bun for plugins | A recipe that brings Postgres. Bun only when needed (item 6). Local accounts (item 7) |
| The move is most of Crow | About 150,000 lines of Rust, a Bun workspace, and SDK toolchains for C#, Python and the JVM arrive in a repository whose CI knows Rust, Python and Ansible | Phase 1 moves code without changing it and keeps Crow's scripts. Merge the two CI planners (`ci/plan.py`, `scripts/ci-plan.ts`) then |
| The repositories depend on each other both ways | Crow needs the SDK, the client package and a server binary. Rookery needs a built shell to serve and to run its journeys. A change that touches both sides cannot land in one commit | The contract is already written down and checked: `api/sdk.d.ts`, the manifest schema, the proto. Pin versions both ways. Keep the fixture journeys small |
| Pulling the connection code out of the shell is a refactor, not a move | Only `shell/src/rpc.ts` is clearly protocol. The shell's loader for plugin client halves and the stream code sit among UI files (inferred from file names) | Do it in the Crow repository in phase 0, where the shell's tests are |
| The move lands in the middle of Crow's own plan | Nine phases of `platform-split.md` are marked in progress or partly done (section 2), and `apiVersion` 1 is not declared stable | Open items travel as they are |
| Rookery's host model has to carry what the kernel expects of an environment | The limits Crow recorded for berth 0.6 (section 4, Terminals). A host with an owner and a host with an inbound link are new. Users' own machines are often macOS or Windows, which come after Linux (decision 7) | Fix the limits in `rookeryd` in phase 2. Phase 3 has the connector tests on Linux as its bar. Keep the host protocol free of Unix-only types, and keep a CI build of `crow-connector` for macOS and Windows so it stays compilable even before it is supported |
| Dropping the fake provider slows or thins the kernel's tests | `env-fake` is in memory and scripted. A `rookeryd --single` host is a real process | The simulated hosts already run that way in Rookery's own tests. Keep fault injection as a test link |
| The import loses or mangles data | Five generic tables become a dozen typed ones, and sealed values are re-sealed | The old store is never written. Fixtures of both backends in CI. Counts printed. A bridge release |
| A managed Postgres refuses what raw SQL needs | The kernel's user needs `CREATEROLE`, and a superuser must revoke the advisory lock functions once (`crow/docs/data.md`) | A deployment whose plugins declare no raw SQL needs neither. Say so in the install guide |
| An apply is not a safe job to repeat | Crow's jobs assume a handler that may run twice. Ansible children die with the server | One attempt, failed as interrupted, a person decides |
| The standby cannot reach hosts | Links are SSH from the leader. A standby in another network has the keys and no route | Document the network need. Test in phase 7 |
| Kernel dependencies leak into the client | `sqlx`, `tonic` and the kernel crates must not reach the macOS and Windows builds, `rookeryd` or the connector | The client crate depends on `crow-proto` only. A CI check on the dependency tree |
| Converting existing plugins to one manifest | Every `rookery.json` in `plugins/rookery/` and outside, and every Crow `plugin.json`, has to move to the merged schema | The loader reads old `rookery.json` for one release. `rookery plugin check` names what to change |
| CI time | Crow's local gate took 17 m 40 s, Rookery's end-to-end shards and boots come on top | Both planners already run by changed paths |
| Crow's GitHub CI is unproven | `platform-split.md` says its workflow is disabled and only verified locally | Bring it up in phase 1, on Rookery's runners |

## 13. Sources and gaps

Read for this plan: `rookery/AGENTS.md` and the code under `rookery/crates/` named above; `crow/Crow.md`, `crow/docs/architecture.md`, `platform-split.md`, `data.md`, `plugins.md`, `env-providers.md`, `berth.md`, `implementation.md`, `apps.md` (local accounts) and the code named above; `hatchery/docs/concepts.md`; `parrot/eggs/README.md` and `parrot/README.md`.

Not verified:

- berth's own repository is not on this machine. Everything about importing a berth installation, and about which berth 0.6 limits remain in today's `rookeryd`, is inference.
- Line counts without tests come from a script that skips `#[cfg(test)]` items and `tests.rs` files. They are close, not exact.
- That Crow has no in-kernel job handler, no kv revision, no secret key id and no Rust client for `/ws` rests on searches that found none.
- Which files of `shell/src` and `desktop/src-tauri` are protocol and which are UI. Only the head of `shell/src/rpc.ts` was read.
- Whether `rookeryd` or its session code builds on macOS or Windows. Not needed for now (decision 7).
- That the old and new tables can share one Postgres database was read from the schemas and not tried.
- Whether Crow's kernel can be started in production without the extension host.
- The share of the provisioning code that stays in the core.
- Nothing was built or run. Every statement about behaviour comes from reading code and docs.
