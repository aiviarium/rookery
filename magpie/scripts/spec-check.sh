#!/usr/bin/env bash
# Checks this component's tree, index.heron, with heron: installs the spec
# packages heron.lock pins from aiviarium/specs, read from .cache/specs.git
# (the repository's scripts/specs), then runs heron check. The heron is the
# checkout's own (scripts/heron at the repository's root); HERON names another
# binary. `heron run setup --update` moves the pins to the commit specs.lock
# pins.
set -euo pipefail
cd "$(dirname "$0")/.."
heron="${HERON:-$(git rev-parse --show-toplevel)/scripts/heron}"
# heron run setup syncs the prose styles of the spec's lints, which needs
# Vale: mise.toml's release binary, whose checksum heron.lock records.
command -v vale >/dev/null || { echo "spec-check: no vale on PATH: run mise install at the repository's root" >&2; exit 1; }
eval "$("$(git rev-parse --show-toplevel)/scripts/specs" env)"
"$heron" run setup
"$heron" check
