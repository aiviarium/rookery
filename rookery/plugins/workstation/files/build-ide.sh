#!/usr/bin/env bash
# Build beside the previous release, which can stay running until the new
# one is ready. This directory holds only program files, never user data.
set -euo pipefail
umask 077
revision=$1
[[ $revision =~ ^[a-f0-9]{40}$ ]] || { echo "Check the IDE revision in the Workstation plugin." >&2; exit 1; }
root="$HOME/.local/share/rookery/ide/$revision"
if [[ -x "$root/bin/node" ]]; then exit 0; fi
# A previous build may have been interrupted. Keep the final paths stable
# for native modules, and publish the node link only on success.
mkdir -p "$root/source" "$root/bin"
cd "$root/source"
git init -q
git fetch -q --depth=1 https://github.com/aiviarium/sparrow.git "$revision"
git -c advice.detachedHead=false checkout -q --detach "$revision"
# Follow the supported Node 22 line for the native Theia modules. Keep
# these tools independent of the project's own mise.toml.
cd "$root"
mise install --yes node@22 bun@latest go@latest
mise exec node@22 bun@latest go@latest -- bash -eu <<'BUILD'
  cd source
  command -v npm >/dev/null || { echo "Install the Node distribution with npm." >&2; exit 1; }
  bun install --frozen-lockfile
  bun run --cwd heron/editors/theia build:workspace
  test -s heron/editors/theia/workspace.mjs
  ln -sfn "$(command -v npm)" ../bin/npm
  ln -sfn "$(command -v node)" ../bin/node
BUILD
