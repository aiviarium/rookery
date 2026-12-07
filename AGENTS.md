<!-- heron:begin -->
The spec is the source of truth: index.heron. Find and read it with the heron MCP tools (search, read, impact) or heron query; check it with heron check.

Skills for tasks on this product are in .agents/skills; regenerate them with heron agents, never edit them.
<!-- heron:end -->

# Working on Rookery

Rookery provisions and manages development machines: one Go program, `rookery`, that is the CLI, the server (`rookery serve`), the daemon on each host and the mesh, on Sparrow and Nebula. Hosts are applied with Ansible from bundles it builds; plugins add features, host halves on Bun and client halves that are web modules.

Name the spec rules a pull request implements as `rookery.<section>.<rule>`; after a spec change merges, move the pin with `heron run setup --update`.

## Layout

| Path | What it is |
| --- | --- |
| `rookery/cli/` | The command line; `cli.go` has the table of commands |
| `rookery/install/` | `rookery server install` here and over SSH, `server status` and `doctor`, the firewall and the units |
| `rookery/serve/` + facets | `rookery serve`, its slice of the hub, and the facets of node `rookery` (`hosts`, `profiles`, `provisioners`, `machines`, `mesh`, `plugins`, `console`, `jobs`, `access`, `audit`, `secrets`); `serve.Modules` lists them |
| `rookery/state/` + `rookery/rk/` | Rookery's own state on SQLite, and the contract it implements |
| plugin system | `rookery/plugin/` (the plugin kinds, a Heron package), `plugindef/` (reading `plugin.heron` with Heron's library), `pluginmanager/`, `pluginruntime/` and `exthost/`: installing and running a plugin, the runtime, and the Bun extension host |
| `rookery/plugins/` | The plugins that come with Rookery, embedded, each defined by its `plugin.heron` |
| `rookery/term/` | Terminals: the headless emulator, the holder, key encoding and recorded casts |
| `rookery/mesh/` | Nebula: the CAs, certificates, config, the TUN daemon, user space, and a mesh for tests |
| `rookery/machine/` | `rookery.provisioner@1` in Go: Incus and Docker clients and fakes, the image and cloud-init seeds |
| `rookery/provision/` | Applying: the Ansible role (embedded), bundles and a fake Ansible |
| `rookery/cmd/webdev/` | A hub with fakes for a client's console: `make dev-hub`; flags in `-help` |
| `interfaces/` | The Sparrow interface documents of the facets and their test vectors; change them only through `go run ./cmd/gen` |
| `sdk/` | `@rookery/sdk`: `definePlugin`, `defineServer` and `defineClient` |
| `host/` | `@rookery/host`, the extension host on Bun |
| `api/` | `@rookery/api`: the TypeScript types of every interface, generated |

## Checks

`make go-check` before a PR; `make help` lists the rest.

## Changes that need a step more

- A new interface or a change to one: edit `interfaces/`, then `cd interfaces && go run ./cmd/gen`; `gen -check` fails while the generated files are stale.
- A built-in plugin: edit `rookery/plugins/ID/` and raise the `version` of its `plugin` node in `plugin.heron`. A change to the plugin kinds, `rookery/plugin/package.heron`, raises its `version` too, and a breaking one is a new major of the kinds.
- The extension host or the console: `make host-bundle` or `make web-bundle`, and commit the bundle.
- A migration of the state is a new numbered file in `rookery/state/migrations/`; a migration that ran is never edited, and a test checks it.
- Long work is a job: the method returns a job id, followed with `rookery.jobs.watch`.

## Pins, CI and releases

Sparrow is pinned in `rookery/go.mod` (a release or a main commit's pseudo-version) and in `sdk/` and `host/package.json` (the same commit's release or dev tarball); move them together.

A pull request's CI stays under 5 minutes from push to result, with every cache restore under 30 s, `go test` of the workspace under 30 s warm and one end-to-end test under 20 s unless it makes real machines; one over budget says why or brings it back, and a flaky test is quarantined the day it is seen. A job that can't keep to it, such as `machines`, runs nightly and on main instead, and on a pull request only with the `machines` label; the Go cache is keyed on go.sum and the week and trimmed to what each run used, so it never grows.

A release is a pushed tag `vX.Y.Z`: `make dist` builds the files and `.github/workflows/release.yml` publishes them, a suffix such as `-rc.1` making a pre-release; `rookery version --json` prints the release manifest.

## Conventions

- Commit subjects are short, plain and specific. Add a body only when it explains something the diff does not.
- A comment gives the reason for the code in a sentence.
- Documentation is written for people, in short sentences and with tables for lookups. It has to pass Vale.
- Tests and examples use made-up hosts such as `studio` and addresses from `192.0.2.0/24`, never a real machine or a real configuration.
- Every network wait, readiness poll and installer step has a deadline and fails with a message that says what to do next.
- Secrets never go into argv, logs or the repository. They travel in private files or on standard input.
- Incus and Docker resources a test makes are named for it and removed when it ends.
