# The platform

Rookery's platform provides application primitives (collections, entities, jobs, schedules, hooks, connections, blobs, events, settings and sealing) behind storage interfaces, on Postgres or SQLite, with blobs on a filesystem or S3-compatible storage. On them it builds documents, issues and messages.

`rookery serve` publishes its facets on node rookery, beside the machine facets. Its spec is in [`spec/rookery/`](../../spec/rookery/), and [AGENTS.md](AGENTS.md) maps the code.

Licensed as the repository is, under MIT or Apache-2.0 at your option. The notices of third-party code it bundles are in the repository's [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md).
