#!/usr/bin/env bash
# Checks this repository's tree, index.heron, with heron: installs the spec
# packages heron.lock pins from aiviarium/specs, then runs heron check. HERON
# names a heron binary; otherwise the version below is built into
# .heron/bin. `heron run setup --update` moves the pins to the specs' main.
set -euo pipefail
cd "$(dirname "$0")/.."
# heron is our own tool: pinned so that every checkout checks the same way.
version=e2b41e865f3890f7f736b295d0b042eda259e34a
heron="${HERON:-}"
if [ -z "$heron" ]; then
  heron="$PWD/.heron/bin/heron"
  if [ ! -x "$heron" ] || [ "$(cat .heron/bin/version 2>/dev/null)" != "$version" ]; then
    GOBIN="$PWD/.heron/bin" go install "github.com/aiviarium/heron/cmd/heron@$version"
    echo "$version" > .heron/bin/version
  fi
fi
# heron run setup syncs the prose styles of the spec's lints, which needs
# Vale: pinned, a CI tool, so the styles come out the same.
# The version is heron.lock's and CI's (mono's mise.toml). It is always
# the go-installed build, even beside another Vale on PATH: heron.lock
# records the binary's checksum, which a release download doesn't match.
vale_version=v3.28.1
if [ ! -x .heron/bin/vale ] || [ "$(cat .heron/bin/vale.version 2>/dev/null)" != "$vale_version" ]; then
  GOBIN="$PWD/.heron/bin" go install "github.com/vale-cli/vale/v3/cmd/vale@$vale_version"
  echo "$vale_version" > .heron/bin/vale.version
fi
export PATH="$PWD/.heron/bin:$PATH"
"$heron" run setup
"$heron" check
