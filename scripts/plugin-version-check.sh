#!/usr/bin/env bash
# Fails when a built-in plugin changed without a version bump: its plugin.json
# must change "version" from BASE. CI passes origin/$GITHUB_BASE_REF.
set -euo pipefail
cd "$(dirname "$0")/.."
base="${1:-origin/main}"
if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "plugin-version-check: $base is not a commit" >&2
  exit 2
fi
changed=$(git diff --name-only "$base"...HEAD -- rookery/plugins)
failed=0
for id in $(printf '%s\n' "$changed" | sed -n 's#^rookery/plugins/\([^/]*\)/.*#\1#p' | sort -u); do
  [ "$id" = definitions ] && continue
  # A plugin removed at HEAD has nothing to bump.
  git cat-file -e "HEAD:rookery/plugins/$id/plugin.json" 2>/dev/null || continue
  if ! git diff "$base"...HEAD -- "rookery/plugins/$id/plugin.json" | grep -qE '^[+-][^+-].*"version"'; then
    echo "rookery/plugins/$id changed without a version bump: raise \"version\" in plugin.json" >&2
    failed=1
  fi
done
if [ "$failed" != 0 ]; then
  exit 1
fi
echo "plugin versions follow their changes"
