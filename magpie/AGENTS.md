<!-- heron:begin -->
This repository is managed with Heron: its agent files are generated and gitignored.
After a clone or a pull, run heron agents to write them.
Read .agents/AGENTS.md first: it holds the project map, the commands and the rules.
The spec is the source of truth: index.heron. Find and read it with the heron MCP tools (search, read, impact) or heron query; check it with heron check.
<!-- heron:end -->

# Working on Magpie

Magpie is the platform layer on Sparrow: application primitives (collections, entities, jobs, schedules, hooks, connections, blobs, events, settings and sealing) and the first-party apps built on them (documents, issues and messages).

What Magpie does is specified in aiviarium/specs `magpie/spec/`. Name the spec rules a pull request implements as `magpie.<section>.<rule>`; after a spec change merges, move the pin with `heron run setup --update`.

## Layout

One Go module, `github.com/aiviarium/rookery/magpie`, in `magpie/`.

| Path | What |
| --- | --- |
| `api/`, `api/apitest/` | The facilities contract and its conformance helpers |
| `apps/`, `data/`, `entities/`, `settings/`, `blobs/`, `jobs/`, `events/`, `seal/`, `filter/`, `parts/` | The primitives |
| `documents/`, `issues/`, `messages/`, `sources/` | The first-party apps |
| `cmd/magpie/`, `cli/` | The `magpie` program and its commands |
| `upgrade/`, `upgrade/apply/` | The channel to the upgrade unit that runs as root, and the upgrader, on Sparrow's `upgrade` module |
| `config/`, `serve/`, `slicectl/` | `server.json`; `magpie serve`, which runs Sparrow's `signin` module; the document controller |
| `pg/` | The Postgres backend, the only code that reaches Postgres |
| `facets/` | The Sparrow facets that serve it all |
| `interfaces/` | The interface definitions and `cmd/gen`, which writes `vectors/`, `docs/` and `packages/api/src/index.ts` |
| `packages/api/` | The generated TypeScript package for clients |
| `packages/replica/`, `replica/` | The live documents' Yjs replica, and the Go side that runs its bundle on Bun |
| `internal/` | Helpers: ids, names, ranks, signals, and `hubtest` |

## Building and testing

```bash
make go-check            # build, vet, golangci-lint, gofmt, the generated files and the unit tests
make test                # the tests without Postgres
make pg-up               # a local Postgres for the tests; export what it prints
make test-pg             # every test, on Postgres
make replica-check       # the replica: biome, tsc, bun test, and that replica/bundle is current
make gen                 # after changing interfaces/: vectors, docs and packages/api
make dist                # the release's files in dist/
```

Postgres tests take `MAGPIE_TEST_POSTGRES` and skip without it, except in CI.

## CI

The monorepo's CI runs the `magpie-*` suites a change affects (`scripts/ci/plan --explain`); `release.yml` builds `make dist` on a tag.

## Architecture

`internal/deprule` enforces the dependency and storage rules. Each storage primitive has one conformance suite for all backends.

## Conventions

- Commit subjects are short, plain and specific; commits and pull requests carry no attribution trailers or links to sessions.
