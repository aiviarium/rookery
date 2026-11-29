#!/usr/bin/env bash
# The Docker engine feature's actions. Runs as root.
#   docker.sh status
set -euo pipefail
case ${1:-} in
  status)
    echo
    echo '── Docker'
    docker version | sed -n '/^Server/,$p' | sed -n '1,3p'
    docker info 2>/dev/null | grep -i '^ *runtimes:' || true
    docker ps --all ;;
  *) echo 'Usage: docker.sh status' >&2; exit 2 ;;
esac
