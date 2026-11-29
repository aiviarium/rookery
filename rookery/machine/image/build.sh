#!/usr/bin/env bash
# The machine images of plan section 8, from one recipe (Dockerfile here):
#   - the Docker image $NAME:latest,
#   - the Incus container image $NAME, the same root file system with
#     metadata.yaml. (No templates: Incus refuses an image with templates
#     whose root file system has symlinks, and the kernel names the host.)
# Each is rebuilt when the recipe changes (its SHA-256 is the label and the
# property rookery.recipe) or when it is older than a week, so Ubuntu's
# updates come in; otherwise this does nothing. FORCE=1 rebuilds.
#
#   rookery/machine/image/build.sh            (make machine-images)
#   NAME=rk5a-machine build.sh               another name (the e2e's here)
#   INCUS="sg incus-admin -c" build.sh         Incus from a shell older than the group
#
# Needs Docker, and Incus for the Incus image (skipped without it).
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
NAME=${NAME:-rookery-machine}
MAX_AGE=${MAX_AGE:-604800}
recipe=$(cd "$HERE" && cat Dockerfile metadata.yaml 10-rookery-eth0.network | sha256sum | cut -c1-16)
now=$(date +%s)

incus_cmd() {
  if [ -n "${INCUS:-}" ]; then $INCUS "incus $*"; else incus "$@"; fi
}

fresh_docker() {
  local got created
  got=$(docker image inspect "$NAME:latest" --format '{{index .Config.Labels "rookery.recipe"}} {{.Created}}' 2>/dev/null) || return 1
  [ "${got%% *}" = "$recipe" ] || return 1
  created=$(date -d "${got#* }" +%s 2>/dev/null) || return 1
  [ $((now - created)) -lt "$MAX_AGE" ]
}

if [ "${FORCE:-}" != 1 ] && fresh_docker; then
  echo "docker image $NAME:latest is current (recipe $recipe)"
else
  echo "building docker image $NAME:latest (recipe $recipe)"
  t=$(date +%s)
  timeout 900 docker build -q --pull --label "rookery.recipe=$recipe" -t "$NAME:latest" -t "$NAME:$recipe" "$HERE" >/dev/null
  echo "  built in $(($(date +%s) - t)) s, $(docker image inspect "$NAME:latest" --format '{{.Size}}' | awk '{printf "%.0f MB", $1/1e6}')"
  FORCE_INCUS=1
fi

if ! command -v incus >/dev/null 2>&1; then
  echo "no Incus here: the Incus image is not made"
  exit 0
fi
if ! out=$(incus_cmd list 2>&1 >/dev/null); then
  echo "build.sh: incus is installed but does not answer: $out" >&2
  exit 1
fi

fresh_incus() {
  local props
  props=$(incus_cmd image show "$NAME" 2>/dev/null) || return 1
  grep -q "rookery.recipe: \"\\?$recipe\"\\?" <<<"$props" || return 1
  local made
  made=$(grep -oP 'rookery.built: "?\K[0-9]+' <<<"$props") || return 1
  [ $((now - made)) -lt "$MAX_AGE" ]
}

if [ "${FORCE:-}" != 1 ] && [ -z "${FORCE_INCUS:-}" ] && fresh_incus; then
  echo "incus image $NAME is current (recipe $recipe)"
  exit 0
fi
echo "making incus image $NAME from the docker image"
t=$(date +%s)
work=$(mktemp -d)
trap 'rm -rf "$work"; [ -n "${cid:-}" ] && docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
cid=$(docker create "$NAME:latest")
# A split image: the metadata as one tarball, and docker export's root
# file system as it is for the other.
sed "s/creation_date: 0/creation_date: $now/" "$HERE/metadata.yaml" >"$work/metadata.yaml"
tar -C "$work" --owner=0 --group=0 -cf "$work/meta.tar" metadata.yaml
docker export "$cid" | gzip -1 >"$work/rootfs.tar.gz"
incus_cmd image delete "$NAME" >/dev/null 2>&1 || true
incus_cmd image import "$work/meta.tar" "$work/rootfs.tar.gz" --alias "$NAME" "rookery.recipe=$recipe" "rookery.built=$now" >/dev/null
echo "  made in $(($(date +%s) - t)) s, $(du -h "$work/rootfs.tar.gz" | cut -f1) compressed"
