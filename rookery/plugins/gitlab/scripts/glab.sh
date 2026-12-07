#!/usr/bin/env bash
# The GitLab CLI feature's actions. Runs as the agent.
#   glab.sh status | login
set -uo pipefail

# The tasks write the host for the actions, since a feature's config does
# not reach its script.
host=${ROOKERY_GITLAB_HOST:-}
if [[ -z $host && -r /etc/rookery/gitlab-host ]]; then
  host=$(< /etc/rookery/gitlab-host)
fi
host=${host:-gitlab.com}

case ${1:-} in
  status)
    if ! glab auth status --hostname "$host" >/dev/null 2>&1; then
      jq -n --arg state off --arg summary "Not signed in to GitLab at $host." \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    login=$(glab api --hostname "$host" user 2>/dev/null | jq -r '.username // empty' 2>/dev/null || true)
    if [[ -n $login ]]; then
      summary="Signed in to GitLab at $host as $login"
    else
      summary="Signed in to GitLab at $host."
    fi
    jq -n --arg state ok --arg summary "$summary" --arg host "$host" --arg login "$login" \
      '{state: $state, summary: $summary,
        details: [{label: "Host", value: $host}, {label: "Account", value: $login}]}' ;;
  login)
    glab auth login --hostname "$host" || exit 1
    if glab auth setup-git --help >/dev/null 2>&1; then
      glab auth setup-git --hostname "$host" || true
    else
      glab config set -g git_protocol https
    fi
    echo
    glab auth status --hostname "$host" ;;
  *) echo 'Usage: glab.sh status | login' >&2; exit 2 ;;
esac
