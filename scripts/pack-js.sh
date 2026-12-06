#!/usr/bin/env bash
# Packs Rookery's JS packages for clients into DIR as rookery-api-VERSION.tgz
# and rookery-sdk-VERSION.tgz (make dist). Each is packed from a staging copy
# with its version set and private, scripts and devDependencies removed; the
# committed package.json files never change. Their dependencies are already
# release URLs (Sparrow's tarball), so the tarballs resolve without a registry.
#
#   scripts/pack-js.sh DIR [VERSION]   VERSION unset packs 0.0.0-dev.
#                                      DEV_SHA set (a dev build, for the
#                                      rolling prerelease of main) versions
#                                      the packages 0.0.0-dev.<sha> and names
#                                      the tarballs rookery-<name>-<sha>.tgz.
#                                      Their dependencies are Sparrow's
#                                      tagged release either way.
set -euo pipefail
out="$(cd "$1" && pwd)"
version="${2:-0.0.0-dev}"
# A dev build names the tarballs with the stamp.
stamp="$version"
if [ -n "${DEV_SHA:-}" ]; then
  version="0.0.0-dev.$DEV_SHA"
  stamp="$DEV_SHA"
fi
root="$(cd "$(dirname "$0")/.." && pwd)"
stage="$(mktemp -d "$out/.pack.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
for name in api sdk; do
  mkdir -p "$stage/$name"
  (cd "$root/$name" && tar --exclude=node_modules -cf - .) | tar -xf - -C "$stage/$name"
  node -e '
    const fs = require("fs");
    const [file, version] = process.argv.slice(1);
    const p = JSON.parse(fs.readFileSync(file, "utf8"));
    p.version = version;
    delete p.private; delete p.scripts; delete p.devDependencies;
    fs.writeFileSync(file, JSON.stringify(p, null, 2) + "\n");
  ' "$stage/$name/package.json" "$version"
  (cd "$stage/$name" && npm pack --silent --pack-destination "$stage" >/dev/null)
  mv "$stage"/rookery-"$name"-"$version".tgz "$out/rookery-$name-$stamp.tgz"
  echo "rookery-$name-$stamp.tgz"
done
