#!/usr/bin/env bash
# The GitHub CLI feature's actions. Runs as the agent.
#   gh.sh status | login
set -uo pipefail
case ${1:-} in
  status)
    if ! gh auth status >/dev/null 2>&1; then
      jq -n --arg state off --arg summary 'Not signed in to GitHub.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    login=$(gh api user --jq .login 2>/dev/null || true)
    jq -n --arg state ok --arg summary "Signed in to GitHub as $login" --arg login "$login" \
      '{state: $state, summary: $summary,
        details: [{label: "Host", value: "github.com"}, {label: "Account", value: $login}]}' ;;
  login)
    env -u DISPLAY -u WAYLAND_DISPLAY BROWSER=echo gh auth login --hostname github.com --git-protocol https --web && gh auth setup-git
    echo
    gh auth status ;;
  *) echo 'Usage: gh.sh status | login' >&2; exit 2 ;;
esac
