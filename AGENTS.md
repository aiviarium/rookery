# Working on Rookery

Rookery provisions and manages development machines: one Go program, `rookery`, that is the CLI, the server (`rookery serve`) and the daemon on each host, on Sparrow. Hosts are applied with Ansible from bundles it builds, and plugins, defined in Heron, add features. Magpie, in `magpie/`, is the platform layer on Sparrow with its own module, program and guide: read `magpie/AGENTS.md` before you change it.

## Layout

| Path | What |
| --- | --- |
| `rookery/` | The Go module of Rookery. `cli/` has the table of commands, `install/` the server install, `serve/` and its facets the server, `state/` its SQLite state, `hostd/` the host daemon, `machine/` the Incus and Docker provisioner, `provision/` the Ansible role and bundles, `term/` terminals |
| `rookery/plugin/`, `rookery/plugins/` | The plugin kinds (a Heron package) and the built-in plugins, embedded, each defined by its `plugin.heron` |
| `interfaces/` | The Sparrow interface documents of the facets and their test vectors; change them only through `go run ./cmd/gen` |
| `api/` | `@aiviarium/rookery-api`: the TypeScript types of every interface, generated |
| `magpie/` | Magpie: the primitives, the first-party apps, its program, its interfaces and its replica |
| `spec/` | The specs, in Heron: `rookery/`, `magpie/` and open questions in `planning/`. `index.heron` and `magpie/index.heron` import them |
| `docs/rookery/` | The pages for people, in Heron |
| `scripts/`, `recipes/`, `docker/` | The checks and release tools, the host recipes, the server image |

## Commands

Sparrow is a sibling checkout at the commit in `sparrow.rev`: `git clone https://github.com/aiviarium/sparrow ../sparrow`, then check out that commit. `SPARROW_DIR` names another one. The go.mod files require Sparrow at `v0.0.0`, so `go` needs the workspace file `scripts/go-work` writes: `export GOWORK=$(scripts/go-work)`. `scripts/check` does that itself.

```bash
scripts/check -l            # the lanes
scripts/check go rookery    # named lanes; with none, every push lane
scripts/heron check         # the Sparrow checkout's heron, built into .cache/bin
make help                   # the real-machine suites, dist and a dev hub
```

CI runs the same lanes, one job each, so a failure reproduces with `scripts/check LANE`. A lane that needs a tool this machine lacks says so and skips.

## Spec first

What Rookery does is specified in `spec/rookery/` before it is built. Name the spec rules a change implements as `rookery.<section>.<rule>`. Spec packages import Sparrow's from the sibling checkout's `spec/sparrow/`. `scripts/check spec` runs `heron check`, `lint` and `fmt --check` on every tree.

## Changes that need a step more

- A new interface or a change to one: edit `interfaces/`, then `cd interfaces && go run ./cmd/gen`. `scripts/check gen` fails while the generated files are stale. Magpie's are `make -C magpie gen`.
- A built-in plugin: edit `rookery/plugins/ID/` and raise the `version` of its `plugin` node in `plugin.heron`. A change to the plugin kinds, `rookery/plugin/package.heron`, raises its `version` too, and a breaking one is a new major.
- A migration of the state is a new numbered file in `rookery/state/migrations/`. One that ran is never edited.
- Long work is a job: the method returns a job id, followed with `rookery.jobs.watch`.
- The replica's bundle, `magpie/replica/bundle`, is built by Bun and committed: `make -C magpie replica-bundle` after changing `magpie/packages/replica`.

## CI and releases

Trunk-based: changes land on `main` as one squashed commit each, with no pull requests. CI runs on every push, nightly and on request, never on a pull request. A push stays under 5 minutes. The real machines (`make engine-contract e2e e2e-nest apply-contract`) and the macOS and Windows builds run nightly and by hand only.

A release is a pushed tag `vX.Y.Z`: `.github/workflows/release.yml` runs `make dist` and attaches the files to a GitHub release. A suffix such as `-rc.1` makes a pre-release.

## Conventions

- Commit subjects are short, plain and specific, and name the component: `rookery/hostd: stop a stuck apply`. A body only explains what the diff does not. No attribution trailers and no links to sessions.
- A comment gives the reason for the code in a sentence.
- Documentation is for people, in short sentences and with tables for lookups. It passes Vale.
- Tests and examples use made-up names such as the host `studio` and addresses from `192.0.2.0/24`, never a real machine or configuration.
- Every network wait, readiness poll and installer step has a deadline and fails with a message that says what to do next.
- Secrets never go into argv, logs or the repository. They travel in private files or on standard input.
- Incus and Docker resources a test makes are named for it and removed when it ends.
