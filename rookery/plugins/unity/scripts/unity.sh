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
    echo '── Unity'
    unity auth status
    unity license status
    echo ;;
  status)
    export UNITY_NON_INTERACTIVE=1
    echo
    echo '── Unity'
    unity --version && unity editors --installed ;;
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
