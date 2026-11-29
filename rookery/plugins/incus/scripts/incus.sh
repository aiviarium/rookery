#!/usr/bin/env bash
# The Incus server feature's actions. Runs as root.
#   incus.sh status
set -euo pipefail
case ${1:-} in
  status)
    echo
    echo '── Incus'
    incus version
    incus storage list --format compact
    incus list --format compact --columns nst ;;
  *) echo 'Usage: incus.sh status' >&2; exit 2 ;;
esac
