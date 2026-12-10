#!/usr/bin/env bash
# Writes documents/<interface>.sparrow, the canonical interface documents
# Go embeds, from the Heron tree of each interface here, with
# `heron generate sparrow`, and facets/<facet>.sparrow, the facet document
# of the `sparrow.facet` of its name each tree writes: that facet carries its
# title, icon and doc and the views its tree authors. With --check it writes nothing and fails when a
# document is stale. HERON names a heron binary; otherwise the version
# below is built into .heron/bin.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
docs="$here/../documents"
facets="$here/../facets"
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
  facet="$dir/.heron/sparrow/$name.sparrow"
  if $check; then
    cmp -s "$out" "$docs/$name.sparrow" || { echo "stale: documents/$name.sparrow" >&2; stale=1; }
    if [ -f "$facet" ]; then
      cmp -s "$facet" "$facets/$name.sparrow" || { echo "stale: facets/$name.sparrow" >&2; stale=1; }
    elif [ -f "$facets/$name.sparrow" ]; then
      echo "stale: facets/$name.sparrow, which no tree writes" >&2; stale=1
    fi
  else
    mkdir -p "$docs"
    cp "$out" "$docs/$name.sparrow"
    if [ -f "$facet" ]; then mkdir -p "$facets"; cp "$facet" "$facets/$name.sparrow"; fi
  fi
done
[ "$stale" = 0 ] || { echo "run rookery/interfaces/heron/generate.sh" >&2; exit 1; }
