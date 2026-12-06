#!/usr/bin/env bash
# The Unity Version Control feature's actions. Runs as the agent, and as root for update.
#   vcs.sh account | status | update | login
set -uo pipefail

# The client's configuration names the server and the working mode, and may
# hold a token, so no line of it that could hold one is printed.
conf=${HOME:-}/.plastic4/client.conf

case ${1:-} in
  status)
    echo
    echo '── Unity Version Control'
    cm version
    if [ -f "$conf" ]; then
      echo "Client configuration: $conf"
      grep -Ei 'WorkingMode|<Server>' "$conf" | grep -Eiv 'password|token|secret' || true
    else
      echo "No client configuration at $conf."
    fi ;;
  account)
    echo '── Unity Version Control'
    if [ -f "$conf" ]; then
      cm whoami
    else
      echo 'Not signed in. Signing in is optional.'
    fi ;;
  login)
    exec cm configure ;;
  update)
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -o Dir::Etc::sourcelist=sources.list.d/rookery-unity-vcs.list -o Dir::Etc::sourceparts=- -o APT::Get::List-Cleanup=0
    apt-get install --only-upgrade -y plasticscm-client-core ;;
  *) echo 'Usage: vcs.sh account | status | update | login' >&2; exit 2 ;;
esac
