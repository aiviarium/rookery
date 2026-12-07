#!/usr/bin/env bash
# The machine images (spec: rookery.machines), from one recipe (Dockerfile here),
# in two variants: the target machine as $NAME, and the target apply (the
# machine with what an apply installs, for the e2e's hosts) as
# $NAME-apply. Each variant is
#   - the Docker image $VARIANT:latest,
#   - the Incus container image $VARIANT, the same root file system with
#     metadata.yaml. (No templates: Incus refuses an image with templates
#     whose root file system has symlinks, and the kernel names the host.)
# Each is rebuilt when the recipe changes (its SHA-256 is the label and the
# property rookery.recipe) or when it is older than a week, so Ubuntu's
# updates come in; otherwise this does nothing. FORCE=1 rebuilds.
#
#   rookery/machine/image/build.sh            (make machine-images)
#   NAME=rk-machine build.sh                 another name
#   TARGETS=machine build.sh                 one variant only
#   INCUS="sg incus-admin -c" build.sh       Incus from a shell older than the group
#
# Needs Docker, and Incus for the Incus images (skipped without it).
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
NAME=${NAME:-rookery-machine}
TARGETS=${TARGETS:-machine apply}
MAX_AGE=${MAX_AGE:-604800}
recipe=$(cd "$HERE" && cat Dockerfile metadata.yaml 10-rookery-eth0.network | sha256sum | cut -c1-16)
now=$(date +%s)

incus_cmd() {
  if [ -n "${INCUS:-}" ]; then $INCUS "incus $*"; else incus "$@"; fi
}

# image names a variant's images.
image() {
  if [ "$1" = machine ]; then echo "$NAME"; else echo "$NAME-$1"; fi
}

fresh_docker() {
  local got created
  got=$(docker image inspect "$1:latest" --format '{{index .Config.Labels "rookery.recipe"}} {{.Created}}' 2>/dev/null) || return 1
  [ "${got%% *}" = "$recipe" ] || return 1
  created=$(date -d "${got#* }" +%s 2>/dev/null) || return 1
  [ $((now - created)) -lt "$MAX_AGE" ]
}

fresh_incus() {
  local props made
  props=$(incus_cmd image show "$1" 2>/dev/null) || return 1
  grep -q "rookery.recipe: \"\\?$recipe\"\\?" <<<"$props" || return 1
  made=$(grep -oP 'rookery.built: "?\K[0-9]+' <<<"$props") || return 1
  [ $((now - made)) -lt "$MAX_AGE" ]
}

incus_ok=1
if ! command -v incus >/dev/null 2>&1; then
  echo "no Incus here: the Incus images are not made"
  incus_ok=
elif ! out=$(incus_cmd list 2>&1 >/dev/null); then
  echo "build.sh: incus is installed but does not answer: $out" >&2
  exit 1
fi

work=$(mktemp -d)
cid=
trap 'rm -rf "$work"; [ -n "$cid" ] && docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT

for target in $TARGETS; do
  name=$(image "$target")
  rebuilt=
  if [ "${FORCE:-}" != 1 ] && fresh_docker "$name"; then
    echo "docker image $name:latest is current (recipe $recipe)"
  else
    echo "building docker image $name:latest (recipe $recipe)"
    t=$(date +%s)
    timeout 900 docker build -q --pull --target "$target" --label "rookery.recipe=$recipe" -t "$name:latest" -t "$name:$recipe" "$HERE" >/dev/null
    echo "  built in $(($(date +%s) - t)) s, $(docker image inspect "$name:latest" --format '{{.Size}}' | awk '{printf "%.0f MB", $1/1e6}')"
    rebuilt=1
  fi
  [ -n "$incus_ok" ] || continue
  if [ "${FORCE:-}" != 1 ] && [ -z "$rebuilt" ] && fresh_incus "$name"; then
    echo "incus image $name is current (recipe $recipe)"
    continue
  fi
  echo "making incus image $name from the docker image"
  t=$(date +%s)
  cid=$(docker create "$name:latest")
  # docker create makes /etc/resolv.conf an empty mount point, which leaves
  # the container no name server: put back the link to the stub of
  # systemd-resolved, where DHCP's name servers go.
  mkdir -p "$work/link/etc"
  ln -sf ../run/systemd/resolve/stub-resolv.conf "$work/link/etc/resolv.conf"
  tar -C "$work/link" --owner=0 --group=0 -cf - etc/resolv.conf | docker cp - "$cid:/"
  # A split image: the metadata as one tarball, and docker export's root
  # file system as it is for the other.
  sed "s/creation_date: 0/creation_date: $now/" "$HERE/metadata.yaml" >"$work/metadata.yaml"
  tar -C "$work" --owner=0 --group=0 -cf "$work/meta.tar" metadata.yaml
  docker export "$cid" | gzip -1 >"$work/rootfs.tar.gz"
  docker rm -f "$cid" >/dev/null
  cid=
  incus_cmd image delete "$name" >/dev/null 2>&1 || true
  incus_cmd image import "$work/meta.tar" "$work/rootfs.tar.gz" --alias "$name" "rookery.recipe=$recipe" "rookery.built=$now" >/dev/null
  echo "  made in $(($(date +%s) - t)) s, $(du -h "$work/rootfs.tar.gz" | cut -f1) compressed"
  rm -f "$work/meta.tar" "$work/rootfs.tar.gz"
done
