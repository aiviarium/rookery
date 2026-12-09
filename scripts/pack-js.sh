#!/usr/bin/env bash
# Packs Rookery's JS package for clients into DIR as rookery-api-VERSION.tgz
# (make dist). It is packed from a staging copy with its version set and
# private, scripts and devDependencies removed; the committed package.json
# files never change.
#
#   scripts/pack-js.sh DIR [VERSION]   VERSION unset packs 0.0.0-dev.
set -euo pipefail
out="$(cd "$1" && pwd)"
version="${2:-0.0.0-dev}"
root="$(cd "$(dirname "$0")/.." && pwd)"
stage="$(mktemp -d "$out/.pack.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
name=api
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
mv "$stage"/aiviarium-rookery-"$name"-"$version".tgz "$out/rookery-$name-$version.tgz"
echo "rookery-$name-$version.tgz"
