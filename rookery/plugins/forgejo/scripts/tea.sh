#!/usr/bin/env bash
# The Forgejo and Gitea CLI feature's actions. Runs as the agent.
#   tea.sh status | login
set -uo pipefail

# The tasks write the server address for the actions, since a feature's
# config does not reach its script.
url=${ROOKERY_FORGEJO_URL:-}
if [[ -z $url && -r /etc/rookery/forgejo-url ]]; then
  url=$(< /etc/rookery/forgejo-url)
fi
url=${url:-https://codeberg.org}

# The login tea uses: its default one, or the first.
login_of() {
  jq -r '(map(select(.default == true or .default == "true")) | first) // .[0] // empty'
}

case ${1:-} in
  status)
    logins=$(tea logins list --output json 2>/dev/null) || logins=
    if [[ -z $logins || $logins == null || $logins == '[]' ]]; then
      jq -n --arg state off --arg summary 'Not signed in to a Forgejo or Gitea server.' \
        '{state: $state, summary: $summary, details: []}'
      exit 0
    fi
    entry=$(printf '%s' "$logins" | login_of)
    host=$(printf '%s' "$entry" | jq -r '.url // empty | sub("^[A-Za-z][A-Za-z0-9+.-]*://"; "") | split("/")[0]')
    user=$(printf '%s' "$entry" | jq -r '.user // empty')
    # tea whoami has the login even when the config's user is empty.
    if tea whoami --help >/dev/null 2>&1; then
      who=$(tea whoami 2>/dev/null | head -n1 | sed -e 's/^# //' -e 's/ (.*$//')
      [[ -n $who ]] && user=$who
    fi
    host=${host:-${url#*://}}
    host=${host%%/*}
    if [[ -n $user ]]; then
      summary="Signed in to $host as $user"
    else
      summary="Signed in to $host."
    fi
    jq -n --arg state ok --arg summary "$summary" --arg host "$host" --arg user "$user" \
      '{state: $state, summary: $summary,
        details: [{label: "Host", value: $host}, {label: "Account", value: $user}]}' ;;
  login)
    tea login add --url "$url" || exit 1
    echo
    tea logins list ;;
  *) echo 'Usage: tea.sh status | login' >&2; exit 2 ;;
esac
