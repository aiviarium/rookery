#!/usr/bin/env bash
# The host's storage actions. Run as root, so they work when the agent is over its quota.
#   storage.sh storage
#   storage.sh cleanup [TARGETS]
#
# storage prints one line per place, LABEL<TAB>BYTES<TAB>PATH, then what each executable
# in /etc/rookery/storage.d prints. A line that starts with # is a note for people.
# cleanup prints what it did, then runs each executable in /etc/rookery/cleanup.d. TARGETS
# (true) lets it delete build folders named target that hold a CACHEDIR.TAG.
# Features that own caches install their drop-ins in those folders.
set -uo pipefail
etc=${ROOKERY_ETC:-/etc/rookery}
agent=${ROOKERY_AGENT:-agent}
home=${ROOKERY_AGENT_HOME:-$(getent passwd "$agent" | cut -d: -f6)}
export ROOKERY_AGENT="$agent" ROOKERY_AGENT_HOME="$home"
# The folders where the agent keeps its work.
tmps=(${ROOKERY_TMP_DIRS:-/tmp /var/tmp})
roots=()
for r in "$home" /srv/agent; do [ -d "$r" ] && roots+=("$r"); done

# size LABEL PATH: one line of the report, nothing when the place is not there.
size() {
  [ -e "$2" ] || return 0
  local n
  n=$(du -sxb -- "$2" 2>/dev/null | cut -f1)
  printf '%s\t%s\t%s\n' "$1" "${n:-0}" "$2"
}

# dropins DIR: runs each executable file of DIR, and says so when one fails.
dropins() {
  local f
  for f in "$1"/*; do
    [ -f "$f" ] && [ -x "$f" ] || continue
    "$f" || echo "# ${f##*/} failed with $?"
  done
}

journal_bytes() {
  local human
  human=$(journalctl --disk-usage 2>/dev/null | grep -Eo '[0-9.]+[KMGTP]?B?( |\.|$)' | head -n1 | tr -d ' .B')
  [ -n "$human" ] && numfmt --from=iec "$human" 2>/dev/null
}

storage() {
  local n
  for r in "${roots[@]}"; do
    case $r in "$home") size "Home" "$r" ;; *) size "Agent folder" "$r" ;; esac
  done
  if n=$(journal_bytes) && [ -n "$n" ]; then printf 'Journal\t%s\t%s\n' "$n" /var/log/journal; fi
  size "Apt cache" /var/cache/apt
  for n in "${tmps[@]}"; do size "Temporary files" "$n"; done
  if [ ${#roots[@]} -gt 0 ]; then
    # The ten largest of each, which are what an agent's work leaves behind.
    local kind
    for kind in target node_modules; do
      find "${roots[@]}" -xdev -type d -name "$kind" -prune -print0 2>/dev/null |
        xargs -0 -r du -sxb 2>/dev/null | sort -rn | head -n10 |
        while IFS=$'\t' read -r bytes path; do printf '%s\t%s\t%s\n' "$kind" "$bytes" "$path"; done
    done
  fi
  dropins "$etc/storage.d"
}

# storage_result is the status action's one JSON document: each place of
# storage's report as a detail.
storage_result() {
  local details
  details=$(
    storage | while IFS=$'\t' read -r label bytes path _; do
      [[ -n $label && -n $bytes ]] || continue
      case $label in \#*) continue ;; esac
      value=$(numfmt --to=iec --suffix=B "$bytes" 2>/dev/null || printf '%s B' "$bytes")
      jq -n --arg label "$label" --arg value "$value ($path)" '{label: $label, value: $value}'
    done | jq -s '.'
  )
  jq -n --arg state ok --arg summary 'Disk use on this host.' --argjson details "$details" \
    '{state: $state, summary: $summary, details: $details}'
}

# held lists the files some process has open.
held() {
  find /proc/[0-9]*/fd -maxdepth 1 -type l -printf '%l\n' 2>/dev/null | sort -u
}

# old_tmp removes the files of /tmp and /var/tmp that nobody has touched for 3 days and no process holds.
old_tmp() {
  declare -A open
  local p count=0
  while IFS= read -r p; do [ -n "$p" ] && open["$p"]=1; done < <(held)
  while IFS= read -r -d '' p; do
    [ -n "${open[$p]:-}" ] && continue
    rm -f -- "$p" && count=$((count + 1))
  done < <(find "${tmps[@]}" -xdev -type f -atime +3 -mtime +3 -print0 2>/dev/null)
  find "${tmps[@]}" -xdev -mindepth 1 -type d -empty -mtime +3 -delete 2>/dev/null
  echo "Temporary files: removed $count files older than 3 days that no process holds"
}

# old_targets removes the build folders cargo marked as cache (a target folder with a CACHEDIR.TAG).
old_targets() {
  [ ${#roots[@]} -gt 0 ] || return 0
  local tag dir count=0
  while IFS= read -r -d '' tag; do
    dir=${tag%/CACHEDIR.TAG}
    [ "${dir##*/}" = target ] || continue
    rm -rf -- "$dir" && count=$((count + 1))
  done < <(find "${roots[@]}" -xdev -type f -name CACHEDIR.TAG -path '*/target/CACHEDIR.TAG' -print0 2>/dev/null)
  echo "Build folders: removed $count target folders"
}

cleanup() {
  echo "# Apt cache"
  apt-get clean 2>&1 || true
  echo "# Journal"
  journalctl --vacuum-time=7d 2>&1 || true
  echo "# Temporary files"
  old_tmp
  if [ "${1:-}" = true ]; then
    export ROOKERY_CLEANUP_TARGETS=1
    old_targets
  fi
  dropins "$etc/cleanup.d"
}

case ${1:-} in
  storage) storage_result ;;
  cleanup) cleanup "${2:-}" ;;
  *) echo 'Usage: storage.sh storage | cleanup [TARGETS]' >&2; exit 2 ;;
esac
