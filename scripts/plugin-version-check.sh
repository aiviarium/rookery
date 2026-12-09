#!/usr/bin/env bash
# Fails when a built-in plugin changed without a version bump: its plugin.heron
# must change the plugin node's version from BASE. CI passes
# origin/$GITHUB_BASE_REF.
set -euo pipefail
cd "$(dirname "$0")/.."
base="${1:-origin/main}"
if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "plugin-version-check: $base is not a commit" >&2
  exit 2
fi
# CI checks out the pull request's merge commit alone, with no merge base: there
# the diff from BASE is the change itself.
range="$base...HEAD"
git merge-base "$base" HEAD >/dev/null 2>&1 || range="$base HEAD"
changed=$(git diff --relative --name-only $range -- rookery/plugins)
failed=0
for id in $(printf '%s\n' "$changed" | sed -n 's#^rookery/plugins/\([^/]*\)/.*#\1#p' | sort -u); do
  # A plugin removed at HEAD has nothing to bump.
  git cat-file -e "HEAD:./rookery/plugins/$id/plugin.heron" 2>/dev/null || continue
  if ! git diff $range -- "rookery/plugins/$id/plugin.heron" | grep -qE '^[+-][^+-]*\bversion = "'; then
    echo "rookery/plugins/$id changed without a version bump: raise the plugin's version in plugin.heron" >&2
    failed=1
  fi
done
if [ "$failed" != 0 ]; then
  exit 1
fi
echo "plugin versions follow their changes"
