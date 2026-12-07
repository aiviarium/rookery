# Working on Rookery

Rookery provisions and manages development machines. It is one Go program, `rookery`, on Sparrow and Nebula, with a plain `sparrow hub` as its hub (the rookery-hub unit, config from `rookery hub-config`): the CLI, Rookery itself (`rookery serve`, node `rookery`), the daemon on every host (`rookery hostd`, node `host.<id>`), `box`, and the mesh (`rookery mesh daemon`). Hosts are applied with Ansible locally, from bundles Rookery builds. Plugins add features, host halves that run on Bun, and client halves that are web modules. This file is for coding agents working in this repository.

What Rookery does is specified in [aiviarium/specs](https://github.com/aiviarium/specs), in `rookery/spec/`, published at https://aiviarium.helight.dev/rookery/. A change in behaviour starts there. The Rust system Rookery replaced is at the local tag `rust-final`.

## Layout

| Path | What it is |
| --- | --- |
| `rookery/` | Go module `github.com/aiviarium/rookery/rookery`: the domain, the CLI and `cmd/` |
| `rookery/cmd/rookery/` | `main`: wires the plugin runtime into the CLI (`plugins.go`). `-X main.version` sets the version |
| `rookery/cli/` | The command line. `cli.go` has the table of commands. The commands that run on a host itself (rookeryd, `host join`, box's socket) are in `hostside_linux.go`, with stubs elsewhere |
| `rookery/install/` | `rookery server install`, here (`install.go`, `steps.go`) and over SSH (`remote.go`), `server status` and `doctor` (`status.go`), the host firewall, and the units |
| `rookery/serve/`, `rookery/hubctl/`, `rookery/hubclient/` | `rookery serve`, Rookery as the controller of its slice of the hub, and how everything dials the hub. `rookery/config/sparrowhub.go` turns the hub section into the sparrow hub's config and reads its addrs file |
| `rookery/hosts/`, `profiles/`, `provisioners/`, `machines/`, `meshfacet/`, `pluginsfacet/`, `console/` | The facets of node `rookery`: `rookery.hosts`, `.profiles`, `.provisioners`, `.machines`, `.mesh`, `.plugins` and `.console`. `serve.Modules` lists them |
| `rookery/jobsfacet/`, `accessfacet/`, `auditfacet/`, `secretsfacet/` | `rookery.jobs`, `.access`, `.audit` and `.secrets`, over the state's jobs, grants, audit record and secrets. Administrators are the admin group of their issuer (`group:admin@<issuer ID>`) from the hub, or the local socket. `rookery/facet/caller.go` holds who may call, names, plugin permissions and `Deps.AccessLevel`, shared by these and `HostLevel`; `facet/base.go` their common helpers. Rookery keeps no leases (`Leases` answers unimplemented) and no personal secrets |
| `rookery/hostd/`, `rookery/hostadd/` | rookeryd, and enrolling a host over SSH |
| `rookery/term/` | Terminals: the headless emulator (`vt/`, a copy of charmbracelet/x/vt with the changes its README lists), drawing a screen again for a viewer that joins, key encoding and recorded casts (`testdata/`). `holder/` is the terminal holder, `rookery terminals-holder`, which keeps an account's terminals across rookeryd's restarts and updates. A program's status comes from its own reports (OSC 7501, or the holder's status socket), never from reading its screen |
| `rookery/mesh/` | Nebula: the CAs and signer (`authority`), certificates (`pki`), config files (`nebcfg`), the TUN daemon, Nebula in user space (`meshnet`, `usnet`), and an in-process mesh for tests (`meshtest`) |
| `rookery/meshclient/`, `rookery/oidc/`, `rookery/hubclient/` | A person's machine on the mesh, signing in, and the CLI's hub connection |
| `rookery/machine/` | `rookery.provisioner@1` in Go: Incus and Docker clients and their fakes, held to the real engines by `make engine-contract`, the machine image (`image/`) and cloud-init seeds (`seed/`) |
| `rookery/provision/` | Applying: the Ansible role (`ansible/`, embedded), bundles and a fake Ansible |
| `rookery/zitadel/` | Setting Zitadel up through its APIs |
| `rookery/e2e/` | The end-to-end tests on real machines, a module of its own (chromedp needs a newer Go) |
| `rookery/cmd/webdev/` | A hub with fakes and a rookeryd, for a client's console to run against: `make dev-hub`. It runs on a SQLite state in a temporary folder. `-plugin-servers` turns the server-side plugin runtime (the extension host on Bun) on, which is off by default as in `server.json` `plugins.serverRuntime`; a plugin with a server half needs it. `-plugin DIR` (repeatable) evaluates a local plugin folder (`plugin.json` and its definition entry) in the extension-host sandbox, installs it with a `dev` source, puts its features in the catalogue, and records applies on fake hosts with `fakeansible`. web-1 has a scripted coding agent with a terminal screen that reports its status, `fake-agent` (`internal/agentfixture/`; its path is `fakeAgent` in the startup line, and `-agent-dir DIR` links it as `DIR/fake-agent` so the path is known before start). `-service 'CMD ARGS' -service-facets NAME` runs a program on web-1 as a feature's service, with `-service-config JSON` for ROOKERY_CONFIG and `-interface FILE` for the interface documents rookeryd's node brings with the service's facets, so a client's own service can be tried on a real host |
| `rookery/state/` | Rookery's own state on SQLite, one file at `config.StateFile`: hosts, hub links and grants, the mesh, jobs, stored values, secrets, grants on resources, the audit record and the plugins' records. `*state.Store` implements `rk.State`; `statetest.New` opens one on a migrated copy for a test. `rookery serve` opens it (`cli/daemon.go`); the file's lock keeps two servers off one data directory |
| `rookery/rk/` | The contract of Rookery's state, which `rookery/state` implements: the hosts, hub links, hub grants, mesh, changes, jobs, stored values, secrets, grants on resources and the audit record, and the plain types they carry (`Actor`, `Failure`, `Value`) |
| `rookery/plugindef/`, `rookery/pluginmanager/`, `rookery/pluginruntime/`, `rookery/exthost/` | The plugin system: what a plugin declares (`plugin.json`, its schema, and the definition), installing and running plugins (the sandbox, the jail, records, signing client halves; `testdata/fixture` is the plugin its tests run), the runtime `cmd/rookery` assembles for `rookery serve`, and the extension host on Bun |
| `rookery/exthost/bundle/` | The extension host's bundle, embedded and committed (`make host-bundle`) |
| `rookery/jobs/`, `rookery/seal/` | The job runner over the state's queue, and sealing values at rest with the server's `seal.key`. |
| `interfaces/` | The Sparrow interface documents of Rookery's facets and their test vectors. Change them only through `go run ./cmd/gen` |
| `sdk/` | `@rookery/sdk`: `definePlugin` and its builders for a plugin's definition (`plugin.ts`), `defineServer` for server halves, `defineClient` for client halves. `src/generated.ts` holds the wire types it names |
| `host/` | `@rookery/host`, the extension host on Bun. `rookery serve` starts it and speaks Sparrow with it over a pipe |
| `api/` | `@rookery/api`: the TypeScript types of every interface, generated (`cd interfaces && go run ./cmd/gen`). Rookery has no UI; Crow's Rookery integration draws the console from these |
| `rookery/plugins/` | The plugins that come with Rookery (`backup`, `docker`, `forgejo`, `github`, `gitlab`, `host`, `incus`, `unity`, `workstation`), embedded: each `ID/` has `plugin.json`, `plugin.ts`, its tasks, scripts and `guide.md`. `definitions/` holds their evaluated definitions (`make plugin-definitions`) |
| `recipes/` | `rescue-install`: Ubuntu from a provider's rescue system |
| `install.sh`, `install.ps1` | Install the release's binary: the CLI, or `sh -s -- server` / `host INVITE` |
| `rookery help --json` | The command reference as data, which releases carry as `cli.json` and the guide renders. The guide is in aiviarium/specs (`rookery/docs/`, https://aiviarium.helight.dev/rookery/) |
| `.agents/skills/` | Skills for coding agents, such as installing Rookery. `.claude/skills` links here |

## Skills

Skills for agents are in `.agents/skills/`, each a folder with a `SKILL.md`. `.claude/skills` is a link to the same folder.

| Skill | Use it when |
| --- | --- |
| `install-rookery` | Someone asks you to install or set up Rookery, on their own machine, a server or a host |

A new skill gets its own folder and a row here and in `.agents/skills/README.md`. Its text has to be true to the code and the guide.

## Installing Rookery for someone

- Follow the `install-rookery` skill.
- Wiping disks (`rescue-install`) needs the user's word first, for that machine and those disks.
- Never write an invite, enrolment token or password into a file in the repository.
- Never read or print the files in `/var/lib/rookery/secrets` on a server, or the offline CA's key. Tell the user where the first admin's password is.

## Specs first

What Rookery does is specified in [aiviarium/specs](https://github.com/aiviarium/specs), `rookery/spec/`. This repository imports that spec as a sealed package in `index.heron`, at the commit `heron.lock` pins, and `scripts/spec-check.sh` installs it and checks the tree with `heron`, as CI does.

- A new feature, or a change in behaviour, starts as a spec change, merged in aiviarium/specs (or in its planning tree while questions are open), and is implemented after.
- Before writing code, find the spec sections the change touches. When they don't say what the change does, change the spec first.
- Before opening a pull request, check the implementation against those sections, and name them in the pull request, as `rookery.<section>.<rule>`.
- A pull request that changes behaviour without a matching spec change is incomplete.
- Once the spec change is merged, move the pin with `heron run setup --update` (the heron `scripts/spec-check.sh` pins) and commit `heron.lock` with the code.

## Build and check

Everything runs through `make`, the same locally and in CI (`.github/workflows/ci.yml`, one job per target, chosen by paths). `make help` lists the targets.

| Target | What it runs |
| --- | --- |
| `make go-check` | Build, vet, the key-exchange check (`kex-check`: nothing restricts TLS to classical groups), golangci-lint, gofmt, the unit tests (with `-race`) and the generated files' check. CI runs it as two jobs side by side, check and test |
| `make dep-direction` | The dependency checks alone (they are also part of `make test`): no file Rookery ships names a project that depends on it or sits beside it on Sparrow (`rookery/internal/deprule/names_test.go` says which, what it skips and why), Rookery depends on no such project's module, and it never reaches Postgres |
| `make cross` | The CLI builds for macOS and Windows |
| `make integration` | The whole binary on its SQLite state |
| `make bun-check`, `make host-bundle-check`, `make exthost-test` | biome, tsc and bun test for `sdk/` and `host/`, the embedded bundle against its sources, and the real Bun host from Go |
| `make dev-hub` | The hub with fakes for a client's console; `FRONTEND=DIR` serves a web build at its root |
| `make e2e` | `rookery server install root@ADDRESS` into a fresh Incus container, then hosts, a nest and its machines. `make e2e-machines` is the nest and its machines alone, from a server in the test's process. `ROOKERY_E2E_VM=0` leaves the Incus VM out. Needs Incus (`incus-admin`), Docker and Chrome |
| `make e2e-docker` | Docker mode's whole install on this machine's Docker: it builds the server and machine images, installs a project under `~/work`, and checks health, the local host, backup and restore. It is not in CI, and a later testing pass runs it |
| `make engine-contract`, `make apply-contract` | The Incus and Docker fakes against the real engines, and the fake Ansible against `ansible-playbook` |
| `make dist` | The release's files: `rookery-<os>-<arch>` for each system, `webdev-linux-amd64`, `install.sh`, `install.ps1`, `release.json` and `SHA256SUMS` over them all |
| `make sh-check`, `make vale` | The scripts' syntax, and Vale on the plugins' guides |

The tests that run Bun need Bun 1.4.3 (`exthost.BunVersion`), the version the install puts in place. With an older one, or none, they skip and say so. `ROOKERY_BUN` points at another Bun. Plugin definitions are evaluated in a bubblewrap jail where the host allows one (`rookery/pluginmanager/jail.go`), and the jail's own tests need `bwrap` that can make a jail (on Ubuntu 24.04 and later, the `apparmor` package's profile for it); they skip and say so without. The jail is best effort: without it definitions are evaluated unjailed, with a warning.

Go takes Sparrow from its Go module (`go.mod`), at a tagged version (`go/vX.Y.Z`). The TypeScript side (the SDK and `host/`) takes `@aiviarium/sparrow` from Sparrow's release tarball, named by version in `sdk/package.json` and `host/package.json` and checked by `bun.lock`. To move to another Sparrow release, change both URLs and run `bun install`. A pseudo-version or a commit is only for a pull request that waits for an unreleased Sparrow change.

Budgets: a pull request's CI under 5 minutes from push to result, with every cache restore under 30 s, `go test` of the workspace under 30 s warm, one end-to-end test under 20 s unless it makes real machines. A pull request over budget says why or brings it back, and a flaky test is quarantined the day it is seen. A job that can't keep to it, such as `machines` (real machines, 15 minutes and more), runs nightly and on main instead, and on a pull request only when it carries the `machines` label. A Go cache never grows from run to run: `.github/actions/go` keys it on the go.sum files and the week, and its `save` trims it to what the run used. Most behaviour is tested in one process, with a hub, `rookery serve` and fake hosts linked by Sparrow's in-memory binding and Rookery's state on a temporary SQLite file, fakes of the engines and Ansible.

## Changes that need a step more

- A new interface or a change to one: edit `interfaces/`, then `cd interfaces && go run ./cmd/gen`. `gen -check` fails while the generated files are stale, and facets are held to their interface with `conform.AssertImplements`.
- A built-in plugin: edit `rookery/plugins/ID/`, raise its `version` in `plugin.json`, then `make plugin-definitions` when `plugin.ts` changed.
- The extension host or the console: `make host-bundle` or `make web-bundle`, and commit the bundle.
- A migration of Rookery's state is a new numbered file in `rookery/state/migrations/`. A migration that ran is never edited.
- Long work is a job: a method that starts it returns a job id, followed with `rookery.jobs.watch`.

## Versions and releases

- The version and commit are set at link time (`-X main.version`, `-X main.commit`). A release is a pushed tag `vX.Y.Z`: `.github/workflows/release.yml` runs `make dist` with that version and publishes the files. A tag with a suffix, such as `v0.8.0-rc.1`, makes a pre-release.
- `rookery version --json` prints the release manifest, `release.json` (Sparrow's `go/compat`): every interface in `interfaces/` but the internal ones, `sparrow.protocol`, `rookery.plugin-api` (`plugindef.APIVersion`) and `rookery.capability.<name>` for each of `plugindef.Capabilities`, and as `requires` the interfaces the CLI calls (`calls` in `rookery/cli/version.go`). It is generated, so a version bump in those places is the only edit.

## Conventions

- No plan files here. What a change decides goes into the spec, or its planning tree while open, and open work into an issue. CI fails on files such as `plans/`, `PLAN.md` or `STATUS.md`.
- Commit subjects are short, plain and specific. Add a body only when it explains something the diff does not.
- A comment gives the reason for the code in a sentence.
- Documentation is written for people, in short sentences and with tables for lookups. It has to pass Vale.
- Tests and examples use made-up hosts such as `studio` and addresses from `192.0.2.0/24`, never a real machine or a real configuration.
- Every network wait, readiness poll and installer step has a deadline and fails with a message that says what to do next.
- Secrets never go into argv, logs or the repository. They travel in private files or on standard input.
- Incus and Docker resources a test makes are named for it and removed when it ends.
