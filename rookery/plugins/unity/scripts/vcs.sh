#!/usr/bin/env bash
# The Unity Version Control feature's actions. Runs as the agent, and as root for update.
#   vcs.sh account | status | update | login
set -uo pipefail

# The client's configuration names the server and the working mode, and may
# hold a token, so no line of it that could hold one is printed.
conf=${HOME:-}/.plastic4/client.conf

case ${1:-} in
  status)
    version=$(cm version 2>/dev/null | head -n1)
    if [[ -z $version ]]; then
      jq -n --arg state error --arg summary 'Unity Version Control is not answering.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    if [ -f "$conf" ]; then
      settings=$(grep -Ei 'WorkingMode|<Server>' "$conf" | grep -Eiv 'password|token|secret' | paste -sd, - || true)
      details=$(jq -n --arg version "$version" --arg conf "$conf" --arg settings "$settings" \
        '[{label: "Version", value: $version}, {label: "Client configuration", value: $conf}, {label: "Settings", value: $settings}]')
    else
      details=$(jq -n --arg version "$version" --arg conf "none at $conf" \
        '[{label: "Version", value: $version}, {label: "Client configuration", value: $conf}]')
    fi
    jq -n --arg state ok --arg summary "Unity Version Control $version" --argjson details "$details" \
      '{state: $state, summary: $summary, details: $details}' ;;
  account)
    if [ -f "$conf" ] && who=$(cm whoami 2>/dev/null) && [[ -n $who ]]; then
      jq -n --arg state ok --arg summary "Signed in as $who" --arg who "$who" \
        '{state: $state, summary: $summary, details: [{label: "Account", value: $who}]}'
    else
      jq -n --arg state off --arg summary 'Not signed in. Signing in is optional.' \
        '{state: $state, summary: $summary, details: []}'
    fi ;;
  login)
    exec cm configure ;;
  update)
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -o Dir::Etc::sourcelist=sources.list.d/rookery-unity-vcs.list -o Dir::Etc::sourceparts=- -o APT::Get::List-Cleanup=0
    apt-get install --only-upgrade -y plasticscm-client-core ;;
  *) echo 'Usage: vcs.sh account | status | update | login' >&2; exit 2 ;;
esac
