<!-- heron:begin -->
This repository is managed with Heron: its agent files are generated and gitignored.
After a clone or a pull, run heron agents to write them.
Read .agents/AGENTS.md first: it holds the project map, the commands and the rules.
The spec is the source of truth: index.heron. Find and read it with the heron MCP tools (search, read, impact) or heron query; check it with heron check.
<!-- heron:end -->

# Working on Rookery

Rookery provisions and manages development machines: one Go program, `rookery`, that is the CLI, the server (`rookery serve`), and the daemon on each host, on Sparrow. Hosts are applied with Ansible from bundles it builds; plugins, defined in Heron, add features and client halves that are web modules.

Name the spec rules a pull request implements as `rookery.<section>.<rule>`; after a spec change merges, move the pin with `heron run setup --update`.

## Layout

| Path | What it is |
| --- | --- |
| `rookery/cli/` | The command line; `cli.go` has the table of commands |
| `rookery/install/` | `rookery server install` here and over SSH, `server status` and `doctor`, the firewall and the units |
| `rookery/serve/` + facets | `rookery serve`, its slice of the hub, and the facets of node `rookery` (`hosts`, `profiles`, `provisioners`, `machines`, `plugins`, `console`, `jobs`, `access`, `audit`, `secrets`); `serve.Modules` lists them |
| `rookery/state/` + `rookery/rk/` | Rookery's own state on SQLite, and the contract it implements |
| plugin system | `rookery/plugin/` (the plugin kinds, a Heron package), `plugindef/` (reading `plugin.heron` with Heron's library), and `pluginmanager/`: installing a plugin, its record and its client half |
| `rookery/plugins/` | The plugins that come with Rookery, embedded, each defined by its `plugin.heron` |
| `rookery/term/` | Terminals: the headless emulator, the holder, key encoding and recorded casts |
| `rookery/meshleftover/` | What an earlier release's Nebula mesh left on a machine, so the server and hosts can take it away |
| `rookery/machine/` | `rookery.provisioner@1` in Go: Incus and Docker clients and fakes, the image and cloud-init seeds |
| `rookery/provision/` | Applying: the Ansible role (embedded), bundles and a fake Ansible |
| `rookery/cmd/webdev/` | A hub with fakes for a client's console: `make dev-hub`; flags in `-help` |
| `interfaces/` | The Sparrow interface documents of the facets and their test vectors; change them only through `go run ./cmd/gen` |
| `api/` | `@aiviarium/rookery-api`: the TypeScript types of every interface, generated |

## Checks

`make go-check` before a PR; `make help` lists the rest.

## Changes that need a step more

- A new interface or a change to one: edit `interfaces/`, then `cd interfaces && go run ./cmd/gen`; `gen -check` fails while the generated files are stale.
- A built-in plugin: edit `rookery/plugins/ID/` and raise the `version` of its `plugin` node in `plugin.heron`. A change to the plugin kinds, `rookery/plugin/package.heron`, raises its `version` too, and a breaking one is a new major of the kinds.
- A migration of the state is a new numbered file in `rookery/state/migrations/`; a migration that ran is never edited, and a test checks it.
- Long work is a job: the method returns a job id, followed with `rookery.jobs.watch`.

## Pins, CI and releases

Sparrow and Heron are the monorepo's own: `go.work` and the replaces in `rookery/go.mod` build against `sparrow/` and `heron/`. A release names the Sparrow it installs as its hub with `make dist SPARROW_TAG=vX.Y.Z`.

A pull request's CI stays under 5 minutes from push to result, with `go test` of the workspace under 30 s warm and one end-to-end test under 20 s unless it makes real machines; one over budget says why or brings it back, and a flaky test is quarantined the day it is seen. The real machines (`make engine-contract e2e e2e-nest apply-contract`) and the macOS and Windows builds (`make cross`) run only nightly and by hand (`gh workflow run ci.yml`), never on a pull request or a push to main. Rookery's suites in the monorepo's `scripts/ci/suites/` are make targets, so `make build vet kex-check e2e-check fmt-check lint gen-check test integration sh-check` runs the same checks locally, with the same Go and golangci-lint (`mise.toml`).

A release is a pushed tag `vX.Y.Z`: `make dist` builds the files and `.github/workflows/release.yml` publishes them, a suffix such as `-rc.1` making a pre-release; `rookery version --json` prints the release manifest.

## Conventions

- Commit subjects are short, plain and specific. Add a body only when it explains something the diff does not.
- A comment gives the reason for the code in a sentence.
- Documentation is written for people, in short sentences and with tables for lookups. It has to pass Vale.
- Tests and examples use made-up hosts such as `studio` and addresses from `192.0.2.0/24`, never a real machine or a real configuration.
- Every network wait, readiness poll and installer step has a deadline and fails with a message that says what to do next.
- Secrets never go into argv, logs or the repository. They travel in private files or on standard input.
- Incus and Docker resources a test makes are named for it and removed when it ends.
