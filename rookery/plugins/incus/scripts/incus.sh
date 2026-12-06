#!/usr/bin/env bash
# The Incus server feature's actions. Runs as root.
#   incus.sh status
set -uo pipefail
case ${1:-} in
  status)
    info=$(incus version 2>/dev/null || true)
    version=$(printf '%s\n' "$info" | sed -n 's/^ *version: *//p' | tail -n1)
    if [[ -z $version ]]; then
      jq -n --arg state error --arg summary 'The Incus server is not answering.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    pools=$(incus storage list --format csv 2>/dev/null | wc -l)
    instances=$(incus list --format csv 2>/dev/null | wc -l)
    jq -n --arg state ok --arg summary "Incus server $version" --arg version "$version" --arg pools "$pools" --arg instances "$instances" \
      '{state: $state, summary: $summary,
        details: [{label: "Version", value: $version}, {label: "Storage pools", value: $pools}, {label: "Instances", value: $instances}]}' ;;
  *) echo 'Usage: incus.sh status' >&2; exit 2 ;;
esac
