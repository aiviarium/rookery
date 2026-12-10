#!/usr/bin/env bash
# Writes documents/<interface>.sparrow, the canonical interface documents
# Go embeds, from the Heron tree of each interface here, with
# `heron generate sparrow`. With --check it writes nothing and fails when a
# document is stale. HERON names a heron binary; otherwise the version
# below is built into .heron/bin.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
docs="$here/../documents"
# heron is the checkout's own, built from heron/ (scripts/heron); HERON names another binary.
heron="${HERON:-$(git -C "$(dirname "$0")" rev-parse --show-toplevel)/scripts/heron}"
check=false
[ "${1:-}" = "--check" ] && check=true
stale=0
for tree in "$here"/*/index.heron; do
  dir="$(dirname "$tree")"
  name="$(basename "$dir")"
  [ "$name" = lib ] && continue
  (cd "$dir" && "$heron" generate sparrow >/dev/null)
  out="$dir/.heron/sparrow/$name.interface.sparrow"
  if $check; then
    cmp -s "$out" "$docs/$name.sparrow" || { echo "stale: documents/$name.sparrow" >&2; stale=1; }
  else
    mkdir -p "$docs"
    cp "$out" "$docs/$name.sparrow"
  fi
done
[ "$stale" = 0 ] || { echo "run rookery/platform/interfaces/heron/generate.sh" >&2; exit 1; }
