#!/usr/bin/env bash
# The Incus VM image $NAME: images:ubuntu/24.04/cloud with two changes
# to its metadata, made once by make machine-images.
#   - Its templates are create_only. Incus 7.5.1's agent rewrites the
#     cloud-init seed on every boot until the host has seen it start, and
#     reboots each time, so a VM never comes up (fixed in Incus 7.6.0,
#     lxc/incus 4e799f7287). With create_only it reboots once.
#   - Its vendor-data makes the agent account, which the container image
#     has from its Dockerfile.
# Usage: NAME=rookery-machine-vm vm.sh; INCUS="sg incus-admin -c" as in build.sh.
set -euo pipefail
NAME=${NAME:?}
SRC=${SRC:-images:ubuntu/24.04/cloud}

incus_cmd() {
  if [ -n "${INCUS:-}" ]; then timeout 900 $INCUS "incus $*"; else timeout 900 incus "$@"; fi
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
chmod 0755 "$work"
echo "making incus image $NAME from $SRC"
incus_cmd image export "$SRC" "$work/" --vm >/dev/null
shopt -s nullglob
# A cached image exports as meta-<fingerprint>.tar.xz, one fetched from a
# remote as incus.tar.xz.
metas=("$work"/meta-*.tar.xz "$work"/incus.tar.xz) roots=("$work"/*.qcow2 "$work"/*.img)
[ ${#metas[@]} = 1 ] && [ ${#roots[@]} = 1 ] || { echo "vm.sh: $SRC is not a split VM image" >&2; exit 1; }
meta=${metas[0]} root=${roots[0]}
mkdir "$work/m"
tar -C "$work/m" -xJf "$meta"
sed -i 's/create_only: false/create_only: true/' "$work/m/metadata.yaml"
awk '/nocloud-net\/vendor-data:/ {v=1}
     v && $0 == "        {}" {print "        users:"; print "          - default"; print "          - name: agent"; print "            shell: /bin/bash"; v=0; next}
     {print}' "$work/m/metadata.yaml" >"$work/m/metadata.new"
mv "$work/m/metadata.new" "$work/m/metadata.yaml"
grep -q 'name: agent' "$work/m/metadata.yaml" || { echo "vm.sh: no vendor-data default in $SRC's metadata" >&2; exit 1; }
tar -C "$work/m" --owner=0 --group=0 -cJf "$work/meta.tar.xz" .
incus_cmd image delete "$NAME" >/dev/null 2>&1 || true
incus_cmd image import "$work/meta.tar.xz" "$root" --alias "$NAME" >/dev/null
echo "  imported $NAME"
