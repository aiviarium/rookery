#!/usr/bin/env bash
# The Docker engine feature's actions. Runs as root.
#   docker.sh status
set -uo pipefail
case ${1:-} in
  status)
    version=$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)
    if [[ -z $version ]]; then
      jq -n --arg state error --arg summary 'The Docker engine is not answering.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    containers=$(docker ps --all --quiet 2>/dev/null | wc -l)
    jq -n --arg state ok --arg summary "Docker engine $version" --arg version "$version" --arg containers "$containers" \
      '{state: $state, summary: $summary,
        details: [{label: "Version", value: $version}, {label: "Containers", value: $containers}]}' ;;
  *) echo 'Usage: docker.sh status' >&2; exit 2 ;;
esac
