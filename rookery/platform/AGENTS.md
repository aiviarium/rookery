# Working on the platform

The platform, formerly Magpie, is Rookery's layer of application primitives (collections, entities, jobs, schedules, hooks, connections, blobs, events, settings and sealing) and the first-party apps built on them (documents, issues and messages). Its packages are part of the rookery module; until they are merged into Rookery's program it keeps its own program, `magpie`, and installer. The repository's [AGENTS.md](../../AGENTS.md) has the Sparrow checkout, the lanes and the conventions.

What it does is specified in `spec/rookery/`, in the storage, projects and people sections. Name the spec rules a change implements as `rookery.<section>.<rule>`.

## Layout

Packages of the rookery module, under `github.com/aiviarium/rookery/rookery/platform`, in `rookery/platform/`.

| Path | What |
| --- | --- |
| `api/`, `api/apitest/` | The facilities contract and its conformance helpers |
| `apps/`, `data/`, `entities/`, `settings/`, `blobs/`, `jobs/`, `events/`, `seal/`, `filter/`, `parts/` | The primitives |
| `documents/`, `issues/`, `messages/`, `sources/` | The first-party apps |
| `cmd/magpie/`, `cli/` | The `magpie` program and its commands |
| `upgrade/`, `upgrade/apply/` | The channel to the upgrade unit that runs as root, and the upgrader, on Sparrow's `upgrade` module |
| `config/`, `serve/`, `slicectl/` | `server.json`; `magpie serve`, which runs Sparrow's `signin` module; the document controller |
| `pg/`, `sqlite/` | The Postgres and SQLite backends, the only code that reaches a database |
| `facets/` | The Sparrow facets that serve it all |
| `interfaces/` | The interface definitions and `cmd/gen`, which writes `vectors/`, `docs/` and `packages/api/src/index.ts` |
| `packages/api/`, `packages/docs/` | The TypeScript packages for clients: the generated API and the documents' helpers |
| `packages/replica/`, `replica/` | The live documents' Yjs replica, and the Go side that runs its bundle on Bun |
| `internal/` | Helpers: ids, names, ranks, signals, and `hubtest` |

## Checks

```bash
scripts/check platform          # the tests that need no Postgres, and the conformance coverage of the spec
scripts/check pg                # every test on Postgres, in a throwaway Docker container
scripts/check s3                # the byte stores on S3, against Garage in Docker
scripts/check gen js            # the generated files are current; the Bun packages and the replica bundle
make -C rookery/platform gen    # after changing interfaces/: vectors, docs and packages/api
make -C rookery/platform pg-up  # a local Postgres for single tests; export what it prints as MAGPIE_TEST_POSTGRES
```

Postgres and S3 tests skip without their environment, except in CI.

## Architecture

The module's `internal/deprule` enforces the dependency and storage rules: only `pg/` reaches Postgres. Each storage primitive has one conformance suite for all backends.
