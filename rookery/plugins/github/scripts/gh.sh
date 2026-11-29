#!/usr/bin/env bash
# The GitHub CLI feature's actions. Runs as the agent.
#   gh.sh status | login
set -uo pipefail
case ${1:-} in
  status)
    echo '── GitHub'
    gh auth status 2>&1 | grep -vi 'token:'
    echo ;;
  login)
    env -u DISPLAY -u WAYLAND_DISPLAY BROWSER=echo gh auth login --hostname github.com --git-protocol https --web && gh auth setup-git
    echo
    gh auth status ;;
  *) echo 'Usage: gh.sh status | login' >&2; exit 2 ;;
esac
