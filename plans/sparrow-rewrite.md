# Rookery on Sparrow and Nebula

Status: built, 2026-11-29. Every phase, 0 to 8, is built, and the repository holds only the new system; the Rust tree is at the local tag `rust-final`. The interfaces are in `interfaces/`, and the spikes and their findings in `spikes/`. Every (verify) below is answered there and marked (confirmed) or rewritten. The "As built" notes say where the code differs from this text. It replaces `crow-merge.md` where they disagree. Where this plan is silent, that plan's decisions about the platform's behaviour still hold.

Rookery is rewritten in Go. It speaks only Sparrow: it is a node of a Sparrow hub, and it administers that hub through `sparrow.hub.admin`. Nebula replaces Tailscale, and Rookery is its certificate authority. Hatchery leaves the system. Rookery ships no shell, only a web module that configures it inside whatever shell the Sparrow client runs. The platform (store, data, documents, jobs and the rest of what came from Crow) stays in Rookery, as a semi-detached module.

| Mark | Meaning |
| --- | --- |
| **Decided** | The owner said so. Not reopened here |
| **Proposal** | My choice, with the reason. It stands unless the owner objects |
| (verify) | A fact about Nebula, Zitadel or Sparrow that a spike in phase 0 has to confirm |

## Guidance for everyone working on this

Whatever you build, keep it **extensible**, **fast** and **good to develop with**:

- **Extensible:** new kinds of hosts, provisioners, plugins and callers fit in without changing what exists. Interfaces come before implementations, and nothing is hard-wired that a contract could describe.
- **Fast:** at run time, and in builds, tests and CI. A slow path, a slow test or a slow build is a bug to fix, not something to live with.
- **Good to develop with:** the code is easy to read, easy to run locally and easy to debug. Errors say what to do next, and a new contributor gets from clone to a passing test in minutes.

When two of these pull against each other, say so in the PR and choose deliberately.

## 1. Decisions

1. **Go**, as the other Sparrow systems are. **Decided.**
2. **Sparrow for every call and every transport.** There is no JSON-RPC, no `/ws`, no `/rpc`, and no HTTP API of rookeryd. **Decided.**
3. **Rookery maintains a hub and administers it.** **Decided.**
4. **Nebula, managed by the Rookery server**, replaces Tailscale and Headscale. **Decided.**
5. **Hatchery goes.** **Decided.**
6. **No shell.** Rookery publishes a web module that configures it. **Decided.**
7. **API first, for any caller.** Every capability is a facet first. The Sparrow client and the web module are one consumer among many. Facets work for servers, nodes, service accounts and callers Rookery has never seen, with no UI and no Web Profile in between. Methods made only for a UI are a narrow exception, and they live apart (section 11). **Decided.**
8. **Rookery stays the remote server system**: hosts, nodes, machines, provisioning, applying, sessions, and the services hosts offer, now as Sparrow facets. **Decided.**
9. **The platform stays in Rookery, semi-detached.** Storage, data, documents, jobs, the plugin runtime and the other facilities are Rookery's, so Rookery's own parts and other applications such as Crow depend on Rookery's contracts, not on Crow's. It is a module of its own, so most of CI doesn't touch it. **Decided.**
10. **Zitadel is the default identity provider**, deployed and configured by Rookery's install. The hub can be pointed at any other OIDC provider instead. **Decided.**
11. **No migration.** There is no Rookery install to carry over, and the berth install is not migrated. The rewrite starts clean, with no compatibility layers. **Decided.**
12. **Setting up is easy, and the CLI does it.** `rookery` installs a server, and enrols hosts, on another machine over SSH, or on the machine it runs on from a shell. It's one command with good defaults, and running it again is safe (section 15). **Decided.**

## 2. What changes, in one table

| Today | After |
| --- | --- |
| Rust, about 300,000 lines in 21 crates, plus `client/`, `sdk/` and `host/` in TypeScript | Go: a domain module and a platform module. TypeScript for the web module, the plugin SDK and the extension host |
| `rookery serve` with JSON-RPC on `/ws`, a Unix socket, `POST /rpc` | `rookery serve` is a Sparrow node named `rookery`. It dials in to its hub and has no listening port, apart from a local socket for break-glass (section 9) |
| `ssh HOST sudo -n rookeryd connect` and HTTP/1.1 over its pipes. The server opens every link | rookeryd is a Sparrow node named `host.<id>`. It dials in to the hub over Nebula. SSH is only for first contact, bootstrap and break-glass |
| Tailscale or Headscale, an API key in `tailnet_api_key`, one-use join keys | Nebula. Rookery holds the online CA, allocates overlay addresses, signs short-lived certificates and writes the firewall groups |
| Plugins as Hatchery eggs, `eggs.lock`, `hatchery.kdl` | Plugin sources: folders and git repositories pinned by commit (section 8) |
| Plugin host halves in the Bun extension host over JSON-RPC on standard input and output | The same extension host, speaking Sparrow over the pipe binding. Client halves become signed web modules |
| `rookery-auth`: local accounts, one-time links, OIDC, device sessions, the session cookie | People sign in at Zitadel or another provider. The hub checks the tokens, and Rookery keeps users, groups and grants (section 7) |
| `rookery-store` and the facilities on JSON-RPC methods | The same data model on Postgres, behind Sparrow facets `rookery.data`, `rookery.storage` and so on (section 5) |

## 3. The shape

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
               ┌─────────────────────────────────┼────────────────────────┐
               │ host / node                     │                        │
               │ nebula ── rookeryd (node host.<id>) ◀─ box, services     │
               │                       (pipe binding on a local socket)   │
               └──────────────────────────────────────────────────────────┘
```

### Processes

| Process | Runs | Sparrow role | Notes |
| --- | --- | --- | --- |
| `rookery hub` | On the control host, next to Rookery | Hub | Rookery deploys and upgrades it, as "whatever runs it" (core 10.9). It listens on its overlay IP. A public listener is off unless a web edge is wanted (section 10) |
| `rookery serve` | On the control host | Node `rookery`, and the hub's controller | Dials in. Holds the domain and the platform in one process, on one Postgres. Holds the online CA and the hub's desired document |
| The extension host | A child process of `rookery serve`, on Bun | Peer of `rookery serve` over the pipe binding | Runs plugins' TypeScript host halves, each in a worker. Rookery republishes their facets |
| Zitadel and its login pages | On the control host, in containers | none | The default identity provider, with its own database in the same Postgres |
| `rookeryd` | On every managed host, as root | Node `host.<id>` | Dials in. Publishes the host's facet and the facets of the services on the host |
| `box` and host services | On the host | Clients of rookeryd over the pipe binding on a Unix socket | Never reach the hub themselves |
| `rookery` | The maintainer's machine | Client | Signs in through OIDC and reaches the hub over the mesh |
| `rookery mesh daemon` | Every machine | none | Nebula, with a TUN device. rookeryd writes its config and renews its certificate |

**Proposal: one binary.** `rookery` contains the CLI, `rookery serve`, rookeryd, box, the hub (`rookery hub`, Sparrow's `hub` package) and Nebula (`rookery mesh daemon`, Nebula as a library with its TUN device). Each still runs as a process of its own, from its own systemd unit. Installing anything is copying one file, and the versions on a machine can't drift apart. The extension host is a Bun bundle embedded in the same binary, and Bun comes with the server install. Only Postgres and Zitadel are separate, as containers.

**Proposal: the hub is a separate process, not a library inside `rookery serve`.** Both are Go, so embedding is tempting. But then a Rookery crash would take every host session and terminal with it, and Rookery could no longer be restarted or upgraded while the hub keeps routing. The spec's split between "the hub" and "whatever runs nodes" (10.10) also keeps the hub swappable.

**Proposal: the platform runs in the same process as the domain.** The domain calls the platform through Go interfaces, with no extra hop and one transaction where it needs one. Everyone else calls the platform's facets through the hub. Since the facets are interfaces (section 11), a later version can move the platform into a node of its own without changing any caller outside Rookery.

### Node and facet names

Node IDs have to be stable and match `[a-z0-9-]+(\.[a-z0-9-]+)*` (core 10.2). Host names change; host ids don't.

| Node | ID | Facets |
| --- | --- | --- |
| Rookery, domain | `rookery` | `rookery.hosts`, `rookery.provisioners`, `rookery.resources`, `rookery.profiles`, `rookery.mesh`, `rookery.plugins`, `rookery.access` |
| Rookery, platform | `rookery` | `rookery.data`, `rookery.spaces`, `rookery.entities`, `rookery.documents`, `rookery.storage`, `rookery.settings`, `rookery.secrets`, `rookery.blobs`, `rookery.jobs`, `rookery.topics`, `rookery.events`, `rookery.notify`, `rookery.schedules`, `rookery.audit`, `rookery.users` |
| A plugin's host half | `rookery` | `rookery.p.<plugin>` and below. Rookery publishes them for the extension host (section 8) |
| A host | `host.<id>`, the 32 hex digits of the host id | `host.<id>` implementing `rookery.host@1`, and `host.<id>.svc.<plugin>-<name>` for each service |
| An external provisioner or service | `ext.<id>` | Its own facets, such as one implementing `rookery.provisioner@1` |

The hub sees host facet names with hex ids. The module and the CLI show names from `rookery.hosts`. They map names to facets by `implements` and a `rookery.host.id` annotation.

### Where calls go

- **Control** (apply, provision, change a profile, roll out): client → hub → `rookery`. Rookery then calls `host.<id>` through the hub, as `node:rookery` with the caller's context, so the hub checks both (core 10.4).
- **Data paths** (terminals, files, logs, port forwards, service calls): client → hub → `host.<id>` directly. Rookery is not in the path, so a Rookery restart doesn't drop a terminal. Rookery decides who may do this through the grants it writes (section 7).
- **Platform**: Crow, plugins and other applications call `rookery.data` and the other platform facets through the hub, with their own principal or the user's context.
- **Services on a host**: rookeryd publishes each one as its own facet and relays calls to the service over its local pipe session. One link per host stays the rule, and services never need hub credentials.

## 4. Repository and CI

```text
go.work
rookery/            Go module github.com/aiviarium/rookery/rookery   (domain, CLI, rookeryd, box, cmd/)
platform/           Go module github.com/aiviarium/rookery/platform
  api/              the Go interfaces the domain uses, and nothing else
  ...               store, data, documents' indexes, jobs, facilities, plugin runtime
web/                the web module (Solid, Sparrow UI kit)
sdk/, host/         the plugin SDK and the extension host (TypeScript)
interfaces/         the Sparrow interface documents of section 11, and their test vectors
provision/, plugins/, recipes/, docs/   as today
```

- **The dependency only goes one way.** `platform` never imports `rookery`. `rookery` imports only `platform/api`, and `cmd/rookery` wires the implementation in.
- **The domain's tests run against fakes of `platform/api`**, so they need no Postgres and are fast.
- **CI is chosen by paths**, with a plain path filter per job, not a planner of its own like `ci/plan.py`:

| Changed | Runs |
| --- | --- |
| `rookery/` | Domain tests, vet, lint, the domain e2e tests |
| `platform/` | Platform tests on Postgres, the data layer's conformance |
| `platform/api/` or `interfaces/` | Both, plus the integration job |
| `sdk/`, `host/` | Bun checks and the extension host tests |
| `cmd/` | The integration job: the whole binary with the platform on Postgres |

The integration job also runs on `main` after every merge, so a platform change that breaks the domain shows up even when the PR didn't touch `platform/api`.

### Keeping CI fast

CI time was the biggest headache last time. Today's CI takes 5 to 12 minutes, needs its own caching planner, applies the Ansible role in containers for every end-to-end shard, and has a boot workflow that has failed every day this week. Speed is a requirement from the first commit, not something to fix later.

**Budgets.** Every PR shows its CI time. A change that pushes a budget over has to say why in the PR, or bring it back under.

| What | Budget |
| --- | --- |
| A pull request, wall clock, from push to result | 5 minutes |
| Build, vet, lint and unit tests, the first signal | 2 minutes |
| `go test ./...` on a warm laptop (`make go-test`: a workspace has no root module, so the three modules are named) | 30 seconds |
| One end-to-end test | 20 seconds, apart from those that create real machines |

**How it stays there:**

- **Go's test cache does the skipping.** The build and test caches are kept between runs, so unchanged packages don't run again. There's no hashing planner and no markers.
- **Most behaviour is tested in one process.** A test starts a hub, `rookery serve` and any number of fake hosts in memory, linked by Sparrow's in-memory binding, with fakes of `platform/api`, of the engines and of Ansible. That is where hosts, the mesh's logic, grants, the hub document, jobs and the CLI are tested. It needs no containers, no SSH and no network.
- **Nebula is tested in user space.** The mesh tests run Nebula in-process without TUN. Only one end-to-end test uses real TUN devices.
- **Postgres is shared.** One service container, and a database cloned from a template per test, as today. Only `platform/` and the integration job use it.
- **Fakes are checked against reality.** The engine and Ansible fakes have contract tests that run the same cases against real Incus, Docker and Ansible. Those run when the fake, its provisioner or `provision/` changes, and every night.
- **Ansible runs only when the role changes.** Its tests apply to the pre-built machine images, so they check the role's changes instead of installing packages. The images are rebuilt weekly and whenever their recipe changes.
- **Real machines run in one job.** Incus containers and VMs and Docker on the runner (spike 8: a pre-built image becomes an applied host in 1.4 s with Docker and 2.0 s with an Incus container locally; KVM and Incus's install time on GitHub's runners are checked by the first run of `spikes/8-ci/workflow.yml` in phase 1). It runs when provisioning code changes and every night. It's sharded only once it outgrows its budget.
- **Nothing slow or flaky blocks a PR.** QEMU boots, installer media and long soak tests run on a schedule. A flaky test is quarantined the day it's seen, with an issue, and fixed or deleted.
- **Fail fast.** Build, vet and unit tests start first, and the other jobs are cancelled when they fail.
- **Everything runs locally the same way.** Each CI job is one `make` target or script that runs on a laptop in the same time.
- **The install's end-to-end test is its own module** (`rookery/e2e`, `make e2e`): it drives Zitadel's login pages with chromedp, which needs a newer Go than the workspace targets. It runs a fresh Ubuntu in Incus and is not part of pull requests.

## 5. The platform

The behaviour is what `crow-merge.md` and today's `rookery-store`, `rookery-data`, `rookery-jobs`, `rookery-facilities` and `rookery-documents` define. The rewrite ports it and changes the transport.

| Part | In Go |
| --- | --- |
| Store | Postgres only, pgx, numbered migrations. The schema `rookery`, plugins' collections in `p_<plugin>`, sealed secrets under `ROOKERY_SECRET_KEY`, the leader lock |
| Data | Collections, the structured filter (`FILTER.md` carries over with its tests), live queries and the change feed as Sparrow streams, entities, references, history, search, recents, pins, raw SQL for plugins, schedules, webhooks |
| Jobs | Jobs, leases, durable topics, at-most-once events, notify. The domain's apply, provisioning and roll-outs are jobs of this system, as today |
| Facilities | Settings, storage with revisions, secrets, blobs, connections, access grants, audit, users and groups |
| Documents | See below |
| Plugins | The plugin manifest, its collections and migrations, host halves in the extension host, client halves as web modules |

**Proposal: documents' live replica runs in the extension host, not in Go.** Today it uses `yrs`, and Go has no Yjs implementation to rely on. Bun runs `yjs` itself. Go keeps the tables, versions, indexes and permissions. The extension host keeps the live replica, the sync stream, the Markdown and ProseMirror conversion and server-side edits, as a built-in host half. This is the one platform part that is not in Go.

**What changes in the move:**

- **Webhooks need a public HTTP listener**, and Rookery has none. They're served by a small `/hooks` listener on the control host, off by default. It's the one exception to "no public port", and it's documented as such.
- **Live queries, the change feed and terminals** become Sparrow streams with credit, in place of the JSON-RPC binary channels.
- **Permissions on records** (`access.*`, with inheritance) stay Rookery's. The hub only gates the facet. Rookery reads the acting principal from each call's context and checks the record itself (core 10.6).

## 6. Nebula

### Certificates and CAs

**Proposal: two CAs, trusted side by side by every host.** Nebula has no intermediate CAs (confirmed, spike 2), so a restricted second root takes the place of one.

| CA | Where its key is | Signs | Restricted to |
| --- | --- | --- | --- |
| Online | `rookery serve`, sealed in Postgres | `host`, `node`, `machine`, `user` | Those groups |
| Offline | The owner's machine or a hardware key, created by `rookery mesh ca init` | `hub`, `rookery`, `lighthouse`, `ops` | Those groups |

The CAs are restricted by groups, not networks: Nebula compares a network restriction's prefix length as well, so a certificate for one /32 inside a CA's /24 is refused, and both CAs need the whole range (spike 2). Infrastructure addresses are kept apart instead by allocation and by firewall rules that match both `group` and `ca_name`, so a forged `hub` certificate from the online CA matches nothing.

If the online key leaks, an attacker gets host-level identities only. Sparrow's link credentials, pins and grants still guard everything above the network. `rookery mesh ca init --single` puts both in one CA on the server, for a lab, and says what that gives up.

- **Lifetimes:** host certificates last 7 days and are renewed at half-life. User certificates last 30 days. The online CA lasts a year and is rotated by adding the new CA, re-issuing, then dropping the old one, since hosts trust a set.
- **Renewal:** rookeryd makes its own key pair and sends only the public key to `rookery.mesh.renew`. Rookery fills in the address and groups from its own records, never from the request, and limits the rate per host.
- **Revocation:** short lifetimes first. For emergencies, a blocklist is pushed to every rookeryd, and Nebula reloads it on SIGHUP (confirmed, spike 2: the tunnel drops 1.2 to 2.5 s later).
- **A host that stays offline past expiry** falls off the mesh. That fails safe. It is re-enrolled over SSH.

### Addresses, names and groups

- Rookery allocates overlay addresses from one range, `10.42.0.0/16` by default, set once at `rookery server install`. Infrastructure gets `10.42.0.0/24`. The allocation is a table in Postgres.
- **Names:** the hub and Zitadel have stable names, `hub.mesh.internal` and `id.mesh.internal`. The lighthouse's DNS serves only one name per host, the certificate's (spike 2), so Rookery doesn't rely on it for these: it knows every name it allocates and hands them out with the mesh config. Embedded Nebula in the CLI and the desktop app resolves them itself; `rookery mesh join` with system Nebula, and rookeryd, write them to `/etc/hosts`. The lighthouse's DNS stays on for host names.
- **TLS on the mesh:** Rookery runs a small X.509 CA for mesh services. It is separate from the Nebula CAs. `rookery mesh join` installs it in the user's trust store, so Zitadel's pages and the OIDC issuer URL work in a browser without warnings. The hub keeps its self-signed certificate and pin for nodes.
- Groups are by role, never by person. Rookery writes each host's inbound firewall from them:

| From group | To | Port |
| --- | --- | --- |
| `host`, `node`, `machine`, `rookery`, `user`, `ops` | `hub` | The hub's QUIC port (UDP) and WebSocket port (TCP) |
| `user`, `ops` | `hub` (Zitadel) | 443 |
| `ops` | Every host | 22 |
| `node` | Its own machines | What the provisioners need |
| Everyone | `lighthouse` | Nebula, and DNS |

Most groups need only the hub's port, because all traffic between the parts goes through the hub.

### Lighthouses and relays

The control host is the first lighthouse and relay. That role needs no CA key, but the same host runs the online CA in `rookery serve`. That's a structural risk, accepted for a single-box install and documented: the Nebula daemon is the only thing that listens publicly. A lighthouse can move to its own small host later, as a host feature `nebula/lighthouse`.

### Containers and machines

- **Incus**: a `rookery-nebula` profile adds `/dev/net/tun` to every instance Rookery makes. VMs and system containers run Nebula as a service, each with its own identity (confirmed in unprivileged containers and VMs, spike 3).
- **Docker**: containers inside an Incus instance use the instance's Nebula. A container that needs its own identity gets a Compose sidecar. A per-host gateway with `unsafe_routes` is not built first.
- **MTU**: Rookery writes `tun.mtu` 1300 and refuses anything below 1280. QUIC's first packets must fit: quic-go's default 1280-byte initial packet is dropped at 1300, so Sparrow's WebTransport now starts at 1252 (spike 4). Below a `tun.mtu` of 1228 WebTransport can't work at all.

### Maintainers' machines

`rookery mesh join` makes a key pair, asks for a `user` certificate, and installs the Nebula config and the mesh TLS CA. **Proposal:** the CLI and the Sparrow desktop app embed Nebula in user space (the `service` package on gVisor's netstack), so neither needs a TUN device, root or a daemon. That is what made Tailscale painful. A browser can't use embedded Nebula, so system Nebula is still installed for browser sign-in to Zitadel's console. User-space Nebula is ready (spike 1: TCP, UDP, WebTransport and WebSocket over it, an hour's soak without errors or leaks). Upstream's `service` package can't listen on UDP, so Rookery carries a small fork with `ListenUDP` and sends it upstream.

Joining needs a first credential before the user can sign in, since sign-in goes over the mesh. `rookery mesh join` takes a one-time invite that an admin makes with `rookery mesh invite`. It's valid for a day, and it's what replaces today's one-time links.

**As built in phase 2a**, where it differs from the above:

- `--single` is a flag of `rookery server install`, which makes the CAs. `rookery mesh ca init` makes the offline CA on the owner's machine. `rookery server install root@ADDRESS` makes one by itself in `~/.config/rookery/servers/ADDRESS`, and `rookery mesh ca export` copies it out. From the server's shell, the install takes `--offline-ca-out PATH` or `--single`.
- The online CA's key is made by the install as a file in the server's secrets. `rookery serve` imports it, sealed, into Postgres on first start.
- The offline CA signs the control host's certificate (`hub`, `rookery`, `lighthouse`) for a year. Renewing it means running the install over SSH again. `ops` certificates aren't issued yet.
- An invite's certificate is a `user` certificate with no person. The first renewal after sign-in claims the machine for whoever signed in.
- The mesh TLS CA isn't installed in the user's trust store. The CLI uses its copy in the mesh directory. With embedded Nebula, sign-in runs a SOCKS5 proxy onto the mesh for the browser, and `rookery mesh proxy` keeps one running. `rookery mesh join --system` runs system Nebula (`rookery-mesh`) instead.

## 7. Identity and access

### Sign-in

- `rookery server install` deploys Zitadel and its login pages beside Postgres. It then does what `crow/deploy/setup.sh` does, in Go, against Zitadel's management API: it creates the organisation, an admin, a project with its roles, the PKCE application for the CLI, the desktop app and the module, an API application for the hub, and the action that writes roles as a flat `groups` claim. Running it again changes nothing.
- The hub's static file gets the issuer, the client ID, the Zitadel project ID as audience, and the introspection settings, with an API app's client secret (Zitadel's introspection doesn't accept a private-key JWT from it, spike 6). Sparrow's `OIDCAuthenticator` reads the roles of that project only, and the setup's groups action writes only that project's roles.
- **Without a browser:** `rookery login --device` uses the device authorization grant. Zitadel's `/device` page is still its v1 login, which works beside the v2 pages.
- **Another provider:** `rookery server install --oidc-issuer URL --oidc-client ID` leaves Zitadel out. Nothing in Rookery is specific to Zitadel except the setup step.
- **Automation:** service accounts and personal access tokens come from the provider (Zitadel has both). The hub checks opaque tokens through introspection. Rookery mints no tokens of its own for people.

### Principals

| Who | Principal | How it is authenticated |
| --- | --- | --- |
| A person | `user:<sub>` | An OIDC access token at the hub |
| A service account | `user:<sub>` | The same, from the provider |
| Rookery | `node:rookery` | `["link", credential]`, made at init |
| A host | `node:host.<id>` | `["link", credential]`, made by Rookery at enrolment and handed over with the hub's overlay URL and pin |
| The agent on a host | none at the hub | rookeryd knows it by the Unix socket's peer credentials, like today's host and agent levels |
| A plugin's host half | `node:rookery`, with the user's context | It acts through Rookery, which checks the plugin's own grants first |

Nebula decides who can reach whom, and Sparrow decides who is who and who may call what. Rookery doesn't map overlay addresses to principals, so there is one source of identity, not two.

### Grants

Rookery keeps a row for each user, keyed by issuer and subject and created at first sign-in, and the grants as today: `view`, `use`, `manage` on hosts, provisioners, resources and records, with inheritance. Two places enforce them:

- **At the hub**, per facet: Rookery compiles grants on hosts into `ref.policy` entries, such as `[user:alice, host.<id>, use]` and `[group:ops, host.*, manage]`. Host methods carry `sparrow.level`, so `manage` gates root sessions and `use` the agent's.
- **In Rookery**, per record: the platform checks record-level grants against the acting principal of the call.

## 8. Applying, features and plugins

**Proposal: Ansible stays, and runs on the host.** Rewriting the role would be a project of its own, with nothing to gain. What changes is who runs it:

- Rookery builds the provisioning bundle for one apply: the role, the features the profile lists, the variables and the secrets it needs. It streams the bundle to `host.<id>.apply` as a byte stream.
- rookeryd unpacks it into a private folder, runs `ansible-playbook -c local`, and streams the output back as the job's log.
- After first contact, then, the server needs no SSH to the host, and the operator's machine needs no `ansible-playbook`.

### What gets provisioned, in order

| Priority | Target | First contact |
| --- | --- | --- |
| 1 | Incus containers and VMs, Docker containers | Through the engine's own API, with no SSH: Incus `exec` and file push, Docker `exec` and copy. The node's rookeryd, which reaches the engine locally, pushes the binary and runs `rookery host join` with an invite for this machine. Incus VMs can take the same through `cloud-init.user-data` |
| 1 | Existing servers over SSH | `rookery host add` (section 15) |
| 2 | Cloud machines with cloud-init | A seed that carries the binary's URL and checksum and an invite, which is valid for 24 hours, as the tailnet key is today |
| 3 | The USB installer, the ISO and flashing | After the cut-over. Nothing before it may depend on them, and their QEMU boot tests stay out of the CI that gates pull requests |

Machines are the common case, so they are made cheap. **Proposal:** a pre-built image per engine (an Incus image and a Docker image) has Ubuntu, Nebula's dependencies, Ansible and the `rookery` binary. Creating a machine is then a clone, a `host join` and a short apply, in seconds rather than minutes. A plain Ubuntu image still works, only slower.

**Every route ends in the same `rookery host join`.** It installs Nebula with a certificate, and rookeryd with its link credential and the hub's URL and pin. Rookery then registers `host.<id>` in the hub's document. Only how the binary and the invite get onto the machine differs.

**Plugin sources replace Hatchery.** A source is a folder or a git repository with the package layout of `plugins/rookery/ID/rookery/`: `plugin.json`, tasks, a guide, and optionally host and client halves. Rookery records a source by the commit it read, and installs a newer commit only when someone accepts it. The plugins that come with Rookery are a source built into the release. Hatchery's signatures and `--min-age` go with it. A git source can require signed commits later, if that's wanted.

**The plugin runtime:**

- **Host halves** run in the extension host on Bun, as today. The host speaks Sparrow over the pipe binding (the TypeScript package has it), and the SDK's `definePlugin` keeps its shape. Rookery publishes each plugin's facets as `rookery.p.<plugin>` and checks the plugin's grants before relaying a call to the platform for it.
- **Client halves** become web modules in the plugin's `web.modules`, drawn with the UI kit. Rookery signs them with a namespace key per plugin, under a root key made at init (Web Profile 9.5).
- **Other languages**: superseded. A plugin never opens a node of its own (see the revised model below).

### Plugin model, revised after phase 8

Decided on 2026-11-29 from a review of what plugins do. Every plugin in the repository is content for machines: Ansible features, shell actions, provisioner offers. Server and client halves exist only in the test fixture. This section replaces the service plumbing of phases 3 and 5b, and wins where the phase notes below disagree.

**Principles.**

- One Sparrow node per machine, physical or virtual. Plugins never open nodes. A facet's name shows where it comes from: the machine's node, then the plugin.
- Code over config. A plugin has one general manifest, and everything it contributes is typed code that the compiler and `rookery plugin check` verify. No hand-written JSON beyond the manifest.
- Setup is local. A plugin's setup calls are ordinary API calls on its own machine and never travel through the hub. Whether an API is backed by Sparrow is an implementation detail. Sparrow gets nothing plugin-specific.
- Known before anything runs: who a plugin is, what it may do, and what it puts on a machine can be read without starting it.
- Rookery sets the limit: a plugin never widens what it may do at runtime.
- Everything a plugin creates (grants, jobs, records, webhooks) is tagged with it and removed with it on uninstall.

**The package.**

- `plugin.json`, the manifest, has a fixed schema shipped with the SDK as a JSON Schema: `id`, `name`, `version`, `description`, `license`, `requires` (the Rookery API range and other plugins; replaces `apiVersion`), `entry` (`definition`, and optionally `server` and `client`) and `permissions`. Features, arguments, actions, scripts, jobs and collections never go in it.
- `permissions` are named capabilities, shown in plain words at install and enforced by Rookery: `machines:apply` (its features run as root on the hosts they're applied to), and for a server half `data`, `jobs`, `webhooks`, `secrets:read`, `hosts:view` and so on, one per platform area.
- `plugin.ts`, the definition, exports the contributions through the SDK's typed builders, which emit Sparrow definitions where a contribution has types: features (config type, packages, tasks, units, offers, actions), webhooks, schedules, collections, entity types, settings and commands. Shell scripts are `sh` templates or script files, not strings in JSON. Ansible tasks stay YAML.
- The signature covers the manifest, the definition and every file.

**Install.** The review reads the manifest alone, so a person sees who the plugin is and what it may do before any of its code runs. Once they accept, Rookery evaluates `plugin.ts` in Bun with no platform access, no network and a short time limit, validates the result, also against the permissions, and stores it in Postgres with the version and source commit. From then on the stored definition is what the console shows, what the profile editor's forms come from and what an apply bundles. An upgrade replaces it; what the new version drops is retired, and a retired collection keeps its data until uninstall.

**Machine content speaks Sparrow.** The builders produce Sparrow definitions, so features have no type or argument system of their own:

- A feature's arguments are a Sparrow struct type. Labels, help, defaults, secrets and dynamic choices are field annotations (`rookery.ui.*`).
- A feature applied on a host is a facet of that host's node, `host.<id>.f.<plugin>.<feature>`, published by rookeryd after the apply, like provisioner offers.
- Its actions are methods of that facet:
  - the input is a struct;
  - the output is a stream of lines, or a byte stream for a terminal;
  - confirmations, the account it runs as and `extends` are annotations;
  - running as root carries `sparrow.level: manage`.

  A dynamic choice names another method of the same facet. Every feature facet has a `state` method (applied configuration, units, last apply).
- Provisioner offers stay separate facets implementing `rookery.provisioner@1`.
- A profile is a list of feature instances, each with a value of its feature's config type, checked as Sparrow values. The profile editor and action dialogs are drawn from the types by one schema form in the UI kit.
- Access is the host's grants on its facets, with the method's level annotation deciding use or manage.
- Upgrades follow Sparrow's evolution rules: a plugin keeps its config type compatible or bumps the facet's major version with a migration.
- `Apply.apply`'s input carries the applied features' definitions. rookeryd decodes each typed config into the role's Ansible variables, publishes the feature facets and runs their methods' scripts.
- rookeryd keeps as files only what it needs before it can reach anyone: `host.json`, its credential and the mesh files. `rookeryd.json` and `applied.json` become its own state.
- Removed:
  - host services (`rookery/hostd/services.go`, `services.json`, `Services.list`, `HostService`), which nothing used;
  - `actions.json`;
  - the hand-built `Actions.list` and `Actions.run`.

  Built-in status, update and reboot stay on `host.<id>`. Code on hosts gets designed when a real case arrives, behind rookeryd.

**Server code.**

- Server halves run in the extension host. Their setup calls (`rk.jobs.handle`, `rk.facet`, settings) are local calls over the extension host's pipe.
- A plugin's API is the facets it builds in code. node rookery publishes them as `rookery.p.<plugin>…` through `platform/plugins/relay.go`, accepting only names under the plugin's own prefix. `provides.services` goes; a call from one plugin to another is a call to the other's facet, acting for the person.
- Job kinds are dynamic: a server half registers each kind with its handler (`rk.jobs.handle(kind, options, fn)`), at start or later, only under its own id (`<plugin>.*`). Anyone with the right queues jobs. A job of a kind nobody handles waits, as the queue already allows, and uninstalling fails the plugin's waiting jobs.
- Fixed webhooks and schedules are in the definition, so they exist and queue jobs while the plugin is down. Ones that depend on data, such as one webhook per repository, are added at runtime (`rk.webhooks.add`) under the same permissions.
- The platform's APIs (entities, documents, raw SQL, storage, events, settings, users, commands) are Rookery's own and take the same path: fixed parts in the definition, use through the SDK, access by permissions.
- The extension host's per-plugin tokens enforce the permissions on every call.

**Many facets.** Features as facets means one facet per applied feature per host; 100 hosts with 100 features each is 10,000 facets, and that must not make anything noticeably slower. Today's hub would: spike 5 measured 1 MB of schema and about 28 MiB per see-everything session at 901 facets, and every change recomposes every view. Almost all of those facets are copies of about 100 definitions, so Sparrow gets three generic hub changes, listed in section 14:

1. delta refresh of only the viewers whose visible set changed;
2. definitions sent and held once by hash, with each instance as its name and facet ID;
3. shared decoded schemas and codecs for sessions with the same view.

Spike 5 extended to 100 feature facets per node checks it. The plugin model doesn't ship before that check passes.

**Removed from the manifest:** `provides` and all of `contributes`. **Closed gaps:** actions never reaching the host, and uninstall leaving grants behind.

**As built in phase 5b**, where it differs from the above or fills it in:

- The extension host publishes `rookery.p.<plugin>` (the plugin's rpc and commands) and `rookery.p.<plugin>.<service>` for each service it provides. Rookery relays calls with `session.Relay` and hands the host an opaque token per call, so a worker can't act as another plugin or person. Workers share one process: tokens guard the API, not memory.
- A client half's module id is `rookery.p.<plugin>.client`, signed by a publisher key per plugin certified for `rookery.p.<plugin>.` under the web root key, which is sealed in Postgres. `web.keys` goes into `ref.web` only when the hub has the Web Profile on. The module files go into the hub's modules directory (`hubserver.Config.ModulesDir`, by default `<DataDir>/modules`). The hub's `WebRoots` stay unset, since the root key lives in Postgres and the hub's config is static.
- The host's bundle is embedded in the binary (`platform/exthost/bundle`, checked against its sources in CI). Bun is found at `$ROOKERY_BUN`, `/usr/lib/rookery/bun` or on the PATH. `rookery server install` puts Bun 1.4.3 at `/usr/lib/rookery/bun`, downloaded from its GitHub release and checked against the release's SHA-256, or from `--bun FILE` on a server that can't download it. Without Bun, `rookery serve` runs without plugins and live documents and logs a warning. It writes only beneath its state directory, `/var/lib/rookery/serve` (blobs and the extension host's state), and the hub's modules directory. The install's databases step seals the advisory lock functions of the `rookery` database as Postgres's superuser; on a database nobody sealed, raw SQL for plugins is off with a warning, and the rest runs.
- The `/hooks` listener is on only when the server config's `hooks` names an address. A delivery enqueues the webhook's job, which the plugin's host half runs.
- The `rookery.plugins` facet, with plugin sources, is phase 4's. Phase 5b installs plugins from folders through `platform/plugins.Manager`.

**As built in phase 4**, where it differs from the above or fills it in:

- The role lives in `rookery/provision/ansible` and is embedded in the binary. The built-in plugins are a generated copy of `plugins/rookery/*/rookery` (`make builtin-plugins`, checked by `gen-check`). A bundle is a tar.gz with the role, the profile's plugins and `vars.json`. A feature's arguments become `rookery_<plugin>_<arg>`. rookeryd adds `host.json` with its own paths, and records the apply in `applied.json`. rookeryd installs ansible-core with apt when it runs as root and finds none.
- Profiles are kept in the platform's storage (namespace `rookery.profiles`) as numbered revisions. A host with no stored profile has revision 0, made from its type. A roll-out applies at most 4 hosts at a time, each as a child `hosts.apply` job. Both kinds run once.
- After an apply, a node publishes what its features offer as `host.<id>.prov.<plugin>-<type>`. These facets implement only `describe` of `rookery.provisioner@1`; the engines behind them come later. `Provisioners.types` lists every facet at the hub that implements the interface.
- `rookery.plugins` keeps sources, snapshots and installs in storage (namespace `rookery.plugins`). The built-in source's commit is the SHA-256 of its files, and so is a folder's. A git source is pinned to a commit from `git ls-remote`, fetched at depth 1. A plugin with a host or client half is extracted to `<state>/plugins/<id>` and installed through `plugins.Manager.InstallAt` with its commit. Plugins without halves only need their record. That folder is local to the server that ran the job, so with several servers only the leader's runtime has the plugin. Uninstalling does not yet remove the plugin's grants.
- Members get `use` on `rookery.hosts`, so they can list hosts; Rookery checks their level per host. Changes to grants, owners and parents notify the hub controller through triggers, so a change reaches the hub at once instead of on the 30 s resync.
- The e2e builds its hosts from the Incus image `rk4-ubuntu-2404-apply` (`make apply-image`), which has the role's packages, Docker and Incus. `make apply-contract` checks the fake Ansible (`provision/fakeansible`) against ansible-playbook. The fake offers every type a feature's manifest declares, while the role may offer fewer.
- Ported in phase 5a as built-in plugins in `rookery/provision/plugins` (copied into the binary with the others): `workstation/desktop`, `workstation/toolchains` (mise), `workstation/applications`, `host/cockpit`, and `host/physical`, which replaces the old `laptop` target. `host/physical` changes nothing in a virtual machine or a container; on its own hardware it adds firmware and disk health tools and, on a workstation, the graphical login, and its laptop parts (Wi-Fi, the lid) run only on a laptop, found from the chassis type or a battery, or set with `laptop=yes|no`. Parrot is dropped: herdr core replaces it. Not ported: Cockpit's tailnet certificate and the desktop's guide page beyond the feature's guide.

**As built in phase 8**, the installer media:

- One image is both the ISO and the USB image: Ubuntu Server's live ISO remastered with xorriso (`rookery/media`, `rookery media build`). It carries the `rookery` binary, a NoCloud autoinstall, the disk policy and, optionally, an invite. `rookery media flash IMAGE --device DEV` writes it only to a whole USB or removable disk with nothing mounted (or a file, or a loop device), after the person types the device's path; `--yes` skips that for tests. `rookery media fetch` downloads the ISO against Ubuntu's `SHA256SUMS`.
- In the installer, `rookery media installer prepare` picks the disk by the policy (never the stick) before anything is partitioned, and `rookery media installer stage` puts the binary, the invite and the `rookery-enrol` unit on the installed system. The install points apt at an address nothing answers, so it runs offline from the ISO in about two minutes with KVM; stage restores Ubuntu's archive. The installer powers off, so a machine that would boot the stick again does not install again.
- On the first boot, `rookery media enrol` runs `rookery host join` with the baked invite, retrying while the network comes up, or asks for an invite on the console. The used invite is removed.
- `make boot-test` (`rookery/media/boottest`, build tag `boot`) boots the USB image and the ISO side by side in QEMU with KVM, against a hub, `rookery serve` and the mesh's lighthouse in the test's process (the guest reaches 127.0.0.1 as 10.0.2.2), and checks that each shows online in `rookery host list`. `.github/workflows/media.yml` runs it weekly and by hand; it replaces the old `boot.yml`.

**Provisioners** are facets implementing `rookery.provisioner@1`. Incus and Docker are written into Rookery in Go, on their official Go clients, and are the reference implementations.

**As built in phase 5a**, where it differs from the above or fills it in:

- The Incus and Docker clients are small hand-written REST clients over the engines' sockets (`rookery/machine/incus`, `rookery/machine/docker`), not the official Go modules, which pull in far more than the dozen calls used. Fakes of both (`fakeincus`, `fakedocker`) are held to the real engines by `make engine-contract`.
- A node serves `rookery.provisioner@1` as `host.<id>.prov.<plugin>-<type>` for incus/server (container, vm) and docker/engine (container). Rookery registers a node's offers by themselves, as `<host>-<plugin>-<type>`, and removes one its connected node no longer offers when it holds no machines. An apply that would drop an offer machines still use is refused.
- A machine for a host gets the node's own rookery binary and a one-time host invite through the engine's exec and file API, runs `rookery host join`, and is then applied with its profile. No SSH anywhere. Incus instances get the `rookery-nebula` profile (MTU 1300).
- Machines start from the machine image (`rookery/machine/image`, `make machine-images`): Ubuntu 24.04 with systemd, ansible-core and the role's base packages, one recipe for Docker and Incus. It is rebuilt when its recipe changes and weekly. `rookery/machine/seed` makes cloud-init seeds that join a machine made elsewhere.
- The CLI's old `resource` and `host create` are `rookery machine create|list|delete|start|stop|exec|logs|seed` and `rookery provisioner types|list|show|add|set|check|remove`. The console has places for machines and provisioners.
- A feature's manifest lists its `units`, which the fake Ansible reports as the role does. The role's end event counts a task a rescue handled as not failed.
- incus/server fits Incus's id range into a container's own, and docker/engine's firewall lets Incus's bridge through.
- The e2e's Incus VM case runs when `ROOKERY_E2E_VM` is not 0.
- The VM image (`rookery/machine/image/vm.sh`) is `images:ubuntu/24.04/cloud` with two changes. Its templates are `create_only`, a workaround for Incus 7.5.0 and 7.5.1, where the agent reboots after rewriting the cloud-init seed before the host sees it start, so a VM reboot-loops forever (introduced by lxc/incus `40a974bab`, fixed in 7.6.0 by `4e799f7287` and `a1fb42b45`). Rookery's machines are always made fresh, so `create_only` costs nothing on a fixed Incus; drop it once 7.5.x is gone. Its vendor-data also makes the `agent` account, which the container image gets from its Dockerfile; that part stays.

**Endpoints of resources** are reached as today: the node's rookeryd dials them, and the caller gets a byte stream through the hub. Machines that run Nebula themselves can also be reached directly at their overlay address.

## 9. Break-glass

Nothing in the normal path may be the only way in:

| What fails | The way in |
| --- | --- |
| The hub | `rookery` on the control host talks to `rookery serve` over its local socket with the pipe binding. The hub's bootstrap admin credential is in a file there |
| Zitadel | The local socket on the control host works without a token. The hub's bootstrap admin works without the provider |
| Rookery | Hosts keep running, and terminals and files still work through the hub |
| Nebula or its firewall | Public SSH, keys only, from `rookery_ssh_from`. It stays open until the owner closes it |
| SSH as well | The provider's console, rescue boot, `incus console` |

Changes to a host's Nebula firewall are applied with an automatic revert. rookeryd keeps the old config and undoes the change unless Rookery confirms it over a new session, the same pattern as the hub's commits.

## 10. Clients

- **`rookery`, the CLI**, keeps today's grammar where it still makes sense (`host add`, `apply`, `run HOST ACTION`, `provisioner`, `secret`), so the docs and today's e2e cases still describe it. It's a Sparrow client in Go with embedded Nebula and OIDC sign-in with PKCE, and it builds on Linux, macOS and Windows.
- **The web module** is published in `web.modules` of the `rookery` facet, drawn with the UI kit (`spec/ui.md`). It has places for hosts, machines, provisioners, mesh, plugins, access and jobs, views for a host, a terminal panel, and commands. It draws in any shell, Crow's included.
- **As built in phase 6**: the module is `rookery.console.web` in `web.modules` of its own facet, `rookery.console`, which also answers the module's overview and per-host summary calls. It is signed with the web root key itself, so it needs no certificate in `web.keys`, and loads eagerly. Its sources are in `web/` (Solid on the UI kit), and the bundle is embedded in the binary (`rookery/console/bundle`, checked against its sources in CI). It has places for the overview, hosts, plugins, access, mesh, jobs and audit. A terminal is a view of a host session, not a panel. Phase 5a added places for machines and provisioners. `rookery/cmd/webdev` runs a hub, `rookery serve` on the in-memory platform with a fake `rookery.plugins`, and a rookeryd, and serves Sparrow's desktop page against them. `make web-e2e` drives that page in headless Chromium.
- **Browsers** reach the hub through the Sparrow desktop app, whose local hub federates with Rookery's hub over the mesh. **Proposal:** no public web edge at first. A public `/connect` edge can be switched on later as a hub listener, without changing Rookery.

## 11. Contracts first

Before any implementation, these interface documents are written, reviewed and published to the hub through `ref.interfaces`, with test vectors in `interfaces/`:

| Interface | What it covers |
| --- | --- |
| `rookery.host@1` | Status, actions, sessions (byte streams, resize, attach to a running session), files, units and logs, secrets and registry logins, apply, mesh renewal, the list of services |
| `rookery.provisioner@1` | Describe, plan, create, destroy, status, endpoints. Today's `provisioner.rs` contract, as typed methods |
| The domain facets of `rookery` | Hosts, profiles, provisioners, resources, mesh, plugins, access |
| The platform facets, `rookery.data@1` and the rest | One interface each, so Crow and plugins are written against them, and a later platform node can implement them |

The starting inventory is today's `api/methods.json` and `rookery-proto`, without the `auth.*` methods, which the provider takes over.

**Rules for every interface:**

- **No assumed client.** A method works the same from the CLI, the module, another server, a node acting for a user, a service account, or a script. It never needs the Web Profile, a ticket, a web module or a person at a keyboard: no prompts, no redirects, no "open this link".
- **Identity comes from the call**, never from a parameter: the session's principal, or the context's (core 10.6). A method that makes sense for unknown callers, such as describing the installation, says so with a `use` grant to `*` in the policy Rookery writes, and is safe to call that way.
- **Long work is a job.** A method that starts work returns a job id, and progress is `rookery.jobs.watch`, so a caller without a UI can follow it, retry or give up.
- **Errors are core codes with typed details**, never text meant only for a human.
- **UI-only methods live in `rookery.console`**: aggregates a screen needs in one call, such as a host page with its jobs and grants. Nothing outside the module depends on it, and it may change with the module. Everything it returns can also be had from the other facets.
- **The CLI uses no private surface.** Anything `rookery` can do, another program can do through the same facets.

## 12. Phases

Each phase ends with something that runs on Linux. Its behaviour is tested in one process, and its few end-to-end tests stay inside the CI budgets of section 4. Today's e2e cases are the checklist of what to cover. The Python harness and the Rust code it tests are not carried over.

| Phase | Builds | Done when |
| --- | --- | --- |
| 0. Spikes and contracts | The spikes below. The interface documents of section 11. The Sparrow items of section 14 | Every (verify) in this plan is answered and the interfaces are reviewed |
| 1. Skeleton | The repository layout and CI planning of section 4. The store core (migrations, leader lock, sealed secrets, settings). `rookery serve` as node `rookery`, hub bootstrap and the document reconciler. Zitadel setup. The CLI as a Sparrow client. The local socket. `rookery server install` on the local machine (section 15) | On a fresh Ubuntu, one `rookery server install` brings up the hub, Zitadel and Rookery, and `rookery host list` works over the hub after an OIDC sign-in |
| 2a. Mesh | Both CAs, the signer, address allocation, groups and firewall, lighthouse and DNS, the mesh TLS CA, `rookery mesh invite` and `join`, renewal. `rookery server install` over SSH, with the offline CA made on the operator's machine | From a laptop, `rookery server install root@ADDRESS` ends with the laptop on the mesh and signed in. Renewal and revocation pass with fake hosts in one process. Real hosts renew once phase 3 is in |
| 2b. Platform, part 1 | Jobs, leases, topics, events, notify, storage, access grants, audit, users | The domain's jobs run on it |
| 3. rookeryd | rookeryd in Go as `host.<id>`: status, actions, sessions, files, units, logs, secrets. Box and services over the local socket. Enrolment over SSH (`rookery host add`) and from the host's own shell (`rookery host join`) | A managed host does everything a managed host does today, with no SSH after enrolment, enrolled either way |
| 4. Apply | Bundles, local Ansible, profiles, plugin sources, roll-outs, nodes' reports of the provisioners they offer | A workstation and a node apply from a fresh Ubuntu |
| 5a. Provisioners | Incus containers and VMs and Docker containers in Go, first contact through the engines' APIs, the machine images, resources, endpoints. Then cloud-init seeds | A node makes an Incus container, an Incus VM and a Docker container, and each is an applied host on the mesh with no SSH used. Today's e2e provisioning tests pass |
| 5b. Platform, part 2 | Data and collections, the filter, live queries, entities, search, raw SQL, schedules, webhooks, the extension host on Sparrow, documents | The data layer's conformance tests pass, and a fixture plugin with host and client halves runs |
| 6. Module | The web module on the UI kit, in the desktop app | The owner manages hosts, plugins and access in the desktop app without the CLI |
| 7. Cut-over | `install.sh` and `install.ps1` for the new binary. The `rookery-server` recipe goes, since `rookery server install` replaces it. `rescue-install` stays as a recipe. The `install-rookery` skill and the docs are rewritten. The Rust crates, `client/`, Tailscale and Hatchery are removed | The repository has only the new system |
| 8. Installer media | The USB installer, the ISO, flashing, and their QEMU boot tests, as a workflow that runs weekly and by hand | A laptop installs from USB and enrols itself |

Phases marked a and b can be built side by side, and they touch disjoint modules. The Rust tree stays in the repository until phase 7 as the reference for behaviour, and gets a `rust-final` tag when it goes.

**As built in phase 7**, the cut-over:

- `rust-final` is a local tag on the last commit with the Rust tree. The crates, `client/`, the Python e2e harness and `tests/`, `ci/`, `container/`, `api/`, `schemas/`, the old `provision/` (with `provision/bin`), the `rookery-server` recipe, Tailscale and Hatchery are gone. Plugins keep their id and version in `plugin.json`; the eggs, `package.kdl` and the registry's `index.json` went, and so did the old provisioners' scripts and `contributes.provisioners`' collections. The Incus feature no longer opens Incus's API on the network, since the node's rookeryd uses the socket. `tests/test_task_names.py` is a Go test in `rookery/provision`.
- The release is `make dist`: `rookery-linux-amd64`, `-linux-arm64`, `-darwin-amd64`, `-darwin-arm64` and `-windows-amd64.exe`, static, cross-compiled on one runner, with `SHA256SUMS`. The CLI now builds for macOS and Windows (`make cross` in CI): the host-side commands (`hostd`, `host join`, `box`, `media enrol`) are Linux only and say so elsewhere. `rookery --version` works. `install.sh` installs the CLI, or with `server`/`host INVITE` installs to `/usr/local/bin` and runs `rookery server install`/`rookery host join`; `ROOKERY_DOWNLOAD_URL` points it at other files. `install.ps1` installs the CLI on Windows.
- `.github/workflows/ci.yml` is the Go workflow, renamed, with a `scripts` job (`make sh-check`) and a `ci` job that sums up the path-chosen jobs for branch protection. Vale runs in the Docs workflow (`make vale`). `spike-8-ci.yml` went; its copy stays in `spikes/8-ci/`. `spikes/` stays as the record of phase 0.
- `recipes/rescue-install` installs Ubuntu 24.04 by default, and with `--invite FILE` enrols the server as a host on its first boot through `install.sh host`.
- Not built: `rookery server upgrade` and `uninstall` (running the install again upgrades the binary and units), and `server install --node`. A node is a host of its own, since the control host's `rookery-mesh` unit is the lighthouse and a host join would install a second one.

### Spikes in phase 0

1. User-space Nebula (`service` package, gVisor netstack) in a Go process: dial and listen, QUIC over it, and stability over a day.
2. Nebula certificate v2: CA restrictions on groups and networks, two CAs trusted together, reloading the blocklist on SIGHUP, the lighthouse's DNS.
3. TUN in an unprivileged Incus container on the target kernel and Incus version.
4. WebTransport between hub and node over Nebula at MTU 1300, through an Incus bridge and a Docker bridge, compared with WebSocket.
5. The hub with 300 dial-in nodes, each publishing a host facet and two service facets: the schema size per session, the time to reconcile a commit, and memory.
6. Zitadel v4 on the mesh: the issuer at `id.mesh.internal` with the mesh TLS CA, PKCE from the CLI and the desktop app, and introspection from the hub.
7. Yjs in the extension host: a documents replica serving a sync stream over Sparrow from Bun, with the Go side holding the tables.
8. CI on GitHub's Linux runners: KVM for Incus VMs, Incus and Docker side by side, and the time from a pre-built image to an applied host.

## 13. Hub bootstrap and ownership

The hub has to know Rookery before Rookery can dial in, and Rookery is what configures the hub. The bootstrap administrator breaks the circle:

1. `rookery server install` writes the hub's static file. It holds the overlay listen address, a self-signed certificate (its pin goes in the data directory), the data directory, the OIDC settings, and a bootstrap administrator whose credential file only the `rookery` account can read.
2. Rookery connects as the bootstrap administrator over the local overlay address. It commits a document that registers node `rookery` with a dial-in credential and grants `node:rookery` `manage` on `sparrow.hub.admin`.
3. It confirms that commit over a new session (hub-admin 2.3). Then it dials in as `node:rookery` and does everything else as that node.

Every later commit is made as `node:rookery`. Rookery confirms it only once its own session still reaches `sparrow.hub.admin` at the new revision, and it confirms over a new bootstrap-administrator session, which no document can lock out. In phase 1, before the mesh, the hub listens on loopback and the server's address, and Rookery dials the loopback endpoint: WebTransport, then WebSocket.

The bootstrap credential stays, for break-glass.

**Rookery is the only writer of the hub's document.** Its Postgres state is the desired state, and the document is computed from it: nodes and their links, the `ref.policy` grants, `ref.interfaces` and `ref.web`.

- **Commits roll back by themselves.** Rookery commits with `confirmWithinMs` and confirms over a new session, so a commit that cuts Rookery off is undone.
- **It watches the hub.** Rookery runs `watch` all the time, shows each node's state in `rookery.hosts`, and overwrites a document anyone else committed.
- **Commits are batched.** Grants change often and every commit replaces the whole document, so Rookery commits at most about once a second. The hub sends new schemas only to sessions whose view changed.

**Two Rookery servers:** a node that dials in again replaces its old session (core 10.2), so a standby must never dial in while the leader runs. The Postgres advisory lock stays. Only the leader holds the hub link, and a standby connects only after it takes the lock.

## 14. What Sparrow needs

Little. Nebula gives ordinary IP addresses, so links, pins and credentials work unchanged, and the hub's OIDC support already covers Zitadel.

| Need | Why | Size |
| --- | --- | --- |
| Introspection and role claims checked against a real Zitadel v4 | Spike 6 | Done: roles are read from the hub's project, the login session survives refreshes, ID tokens are refused as access tokens. The hub's audience is the Zitadel project ID, and introspection uses a client secret |
| A scale check | Spike 5 | Done: views no longer copy every facet under the hub's lock. 300 hosts connect in 5 s and a commit reaches every session in at most 3.5 s. Each see-everything session costs about 28 MiB, and every change recomposes every viewer's schema, so past about 300 hosts the hub needs delta refreshes and shared views |
| Bulk byte streams | Apply bundles and images | Measured: on loopback WebTransport 584 MiB/s, WebSocket 261 MiB/s. Over a 10 ms round trip WebSocket is limited by the 64 KiB default credit to about 6 MiB/s. Rookery raises credit on its byte-stream calls now; credit growth (core 7.4) comes to Sparrow later |
| A Go client for the pipe binding on a Unix socket, with peer credentials | rookeryd and box, `rookery serve` and the extension host, the local break-glass socket | Done: `pipe.Listen`, `pipe.DialUnix`, `Conn.Peer` |
| Dialing over another network stack, and QUIC's first packet size | Embedded Nebula, `tun.mtu` 1300 | Done: `DialAddr` in the dial options, initial packets of 1252 bytes |
| The groups of a call's principal, forwarded to nodes | rookeryd and Rookery give the local, admin and ops groups their levels | Done: metadata key 38 `groups` (core 10.6), set by the hub on calls it forwards |
| Many facets cheaply | Features as facets of their host (section 8): 100 hosts with 100 features each is 10,000 facets, which must not make anything noticeably slower | Open. Three changes: (1) a commit or facet change recomputes only the viewers whose visible set changed, and sends them a delta; (2) facets with the same definition, such as one feature on every host, are sent and held once, by hash, with each instance as its name and facet ID, so a session costs per distinct definition plus a few dozen bytes per instance; (3) sessions with the same view share the decoded schema and codecs. Measure it with spike 5 extended to 100 feature facets per node |

Still open in Sparrow, none blocking phase 1: credit growth (7.4), delta schema refreshes for large hubs, a standard `sparrow.doc` annotation, error-detail types counted as reachable, a fuller `node.FacetBuilder` (type IDs, `implements`, starting from an interface), and a CBOR diagnostic-notation writer.

No spec change is needed for Nebula. The overlay-identity extension from the Ziti discussion is not needed.

## 15. Installing and setting up

The CLI installs Rookery. It does that on another machine over SSH, or on the machine it runs on. Both ways are one implementation: the remote form copies the binary over and runs the local form there, so they can't drift apart. Today's `rookery-server` recipe, Ansible on the operator's machine and the setup key all go.

### Commands

| Command | Runs on | Does |
| --- | --- | --- |
| `rookery server install root@ADDRESS` | The operator's machine | Installs a Rookery server there over SSH, then joins this machine to the mesh and signs it in |
| `rookery server install` | The server itself | The same, from its own shell. It ends with an invite for the first person to join |
| `rookery host add NAME root@ADDRESS` | Any machine signed in to Rookery | Enrols a host over SSH, with `--type` and `--feature` as today |
| `rookery host join INVITE` | The host itself | Enrols the machine it runs on, with an invite from `rookery host invite` |
| `rookery mesh join INVITE` | A person's machine | Joins the mesh and signs in (section 6) |
| `rookery server status` and `doctor` | Anywhere | What runs, what is unhealthy, and the command that fixes each problem |
| `rookery server upgrade` | Anywhere | Replaces the binary on the server and restarts its units one by one, the hub last |
| `rookery server uninstall` | The server | Stops and removes Rookery's units. Data is kept unless `--purge` is given |

From a shell on a machine that has nothing yet:

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sh -s -- server
```

The script checks the binary's SHA-256, puts it in place, and runs `rookery server install`. Given `host INVITE`, it runs `rookery host join INVITE` instead.

### How an install runs

1. **Preflight**: the system and its version, the architecture, memory and disk, free ports, a firewall or Tailscale that's already there, and a Rookery that's already installed. Every problem is listed at once, each with its fix.
2. **Plan**: what will be installed and changed, shown before anything happens. `--plan` stops there.
3. **Questions**: only what has no good default: the public address the lighthouse uses, and the first admin's email. `--yes` takes every default, and `--answers FILE` gives every answer, for scripts and CI.
4. **Steps**: each one checks first and changes only what's missing, so a run that stops halfway is resumed by running it again. Progress is one line per step. A failure names the step, the log file and what to try.
5. **Result**: the server's mesh address, that the hub and Zitadel answer, and the next command to run.

| Step | Installs |
| --- | --- |
| System | Docker from Ubuntu's packages, for Postgres and Zitadel. A host firewall that allows only SSH and Nebula's UDP port, applied with an automatic revert |
| Mesh | The CAs (below), certificates for the hub, Rookery and the lighthouse, and the `rookery mesh daemon` unit |
| Data | Postgres in a container, or the database `--database-url` names |
| Identity | Zitadel and its login pages, set up as in section 7, or the provider `--oidc-issuer` names |
| Hub and Rookery | The `rookery hub` and `rookery serve` units, the hub's static file, and the bootstrap of section 13 |
| Node | With `--node`, the server applies itself as a node with the features given, such as `incus/server`. One machine is then a complete set-up |

### Phase 1, before the mesh

The local install is built without the mesh. The hub (port 7443) and Zitadel (8443, behind a proxy) listen on loopback and on the server's address, and are named by that address, which `--address` sets (the default is the address of the default route). Rookery's own CA signs Zitadel's certificate; it is constrained to `mesh.internal` and to that one address, and the CLI on another machine trusts it with `--ca`. The hub's certificate is self-signed and checked by its pin. The names live in one place in the server's config, so phase 2a swaps in the overlay address and `hub.mesh.internal` and `id.mesh.internal`. Generated secrets are files in `/var/lib/rookery/secrets`, readable by root, or by the `rookery` account for what it runs with. `--images FILE` loads the container images from `docker save` output instead of pulling them. The firewall step does nothing yet.

### Where the offline CA is made

- **Installing over SSH:** the offline CA is made on the operator's machine. It signs the infrastructure certificates there and sends only the certificates. The key never reaches the server. `rookery mesh ca export` writes it somewhere safe.
- **Installing from the server's shell:** there is no other machine. The CLI asks whether to write the offline key to a path, such as a USB stick, and remove it from the server afterwards, or to use one CA (`--single`). It explains what each choice means.

### Hosts

`rookery host add` keeps today's first contact: its own SSH key, or a password or key used once to install it, with the host key recorded. Then the same binary is copied over, and `rookery host join` runs there with an invite the server made for this host. So both ways of enrolling end in the same code. The invite is valid for an hour, and a host can use it once.

As built in phase 3: `rookery host add` runs `rookery host join` over SSH with the invite on standard input, and `sudo -n` when the SSH user isn't root. The agent account defaults to the SSH user when that isn't root. rookeryd checks its certificate every minute and renews at half its lifetime. Sessions live in rookeryd's memory and end when it restarts. Files act as the agent through per-thread file-system credentials, with paths resolved beneath the roots. A service on the host connects to rookeryd's socket and publishes `svc.<plugin>-<name>`, declared in `services.json`; rookeryd republishes it as `host.<id>.svc.<plugin>-<name>`; the revised plugin model in section 8 removes host services. `apply` answered `host.no_apply` until phase 4, which replaced it with `Apply.apply`.

A machine Rookery can't reach over SSH, such as one behind NAT or a laptop, enrols from its own shell with `curl … | sh -s -- host INVITE`. It only needs outbound UDP to the lighthouse.
