# Magpie

Magpie is the platform layer on [Sparrow](https://github.com/aiviarium/sparrow). It provides application primitives (collections, entities, jobs, schedules, hooks, connections, blobs, events, settings and sealing) behind storage interfaces, on Postgres or SQLite, with blobs on a filesystem or S3-compatible storage. On them it builds documents, issues and messages.

Magpie depends only on Sparrow. It installs and runs on its own, with its own program and installer, joins any local or remote Sparrow hub, and serves any client that speaks its interfaces. Its spec is in [`spec/rookery/`](../../spec/rookery/), and [AGENTS.md](AGENTS.md) maps the code.

```bash
curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/magpie/install.sh | sh
```

A release attaches the program as `magpie-OS-ARCH`, with `magpie-install.sh` and `magpie-release.json`, beside the repository's other files.

Licensed as the repository is, under MIT or Apache-2.0 at your option. The notices of third-party code bundled with Magpie are in the repository's [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md).
