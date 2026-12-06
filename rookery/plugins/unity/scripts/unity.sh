#!/usr/bin/env bash
# The Unity CLI feature's actions. Runs as the agent.
#   unity.sh account | status | update | login | license
set -uo pipefail
export UNITY_NO_BANNER=1 UNITY_NO_UPDATE_CHECK=1

activate() {
  unity license activate
  unity license status >/dev/null 2>&1 || unity license activate --personal --accept-eula
  unity license status
}

case ${1:-} in
  account)
    export UNITY_NON_INTERACTIVE=1
    if ! unity auth status >/dev/null 2>&1; then
      jq -n --arg state off --arg summary 'Not signed in to Unity.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    who=$(unity auth status 2>/dev/null | head -n1)
    license=$(unity license status 2>/dev/null | head -n1)
    jq -n --arg state ok --arg summary 'Signed in to Unity.' --arg who "$who" --arg license "$license" \
      '{state: $state, summary: $summary,
        details: [{label: "Account", value: $who}, {label: "Licence", value: $license}]}' ;;
  status)
    export UNITY_NON_INTERACTIVE=1
    version=$(unity --version 2>/dev/null | head -n1)
    if [[ -z $version ]]; then
      jq -n --arg state error --arg summary 'The Unity CLI is not answering.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    editors=$(unity editors --installed 2>/dev/null | paste -sd, - || true)
    jq -n --arg state ok --arg summary "Unity CLI $version" --arg version "$version" --arg editors "$editors" \
      '{state: $state, summary: $summary,
        details: [{label: "Version", value: $version}, {label: "Editors", value: $editors}]}' ;;
  update)
    export UNITY_NON_INTERACTIVE=1
    echo
    echo '── Unity CLI'
    unity self-update --yes ;;
  login)
    env -u DISPLAY -u WAYLAND_DISPLAY BROWSER=echo unity auth login || exit 1
    export UNITY_NON_INTERACTIVE=1
    activate ;;
  license)
    export UNITY_NON_INTERACTIVE=1
    activate ;;
  *) echo 'Usage: unity.sh account | status | update | login | license' >&2; exit 2 ;;
esac
