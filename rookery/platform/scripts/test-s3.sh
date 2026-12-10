#!/usr/bin/env bash
# The platform's byte stores on S3, against Garage in a throwaway container on a
# free port. Needs Docker; says so and skips without it.
set -euo pipefail
cd "$(dirname "$0")/.."
if ! { command -v docker >/dev/null && docker info >/dev/null 2>&1; }; then echo "skip: rookery on S3 needs Docker"; exit 0; fi
name="rookery-test-s3-$$"
dir=$(mktemp -d)
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$dir"' EXIT
cat > "$dir/garage.toml" <<TOML
metadata_dir = "/var/lib/garage/meta"
data_dir = "/var/lib/garage/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "0.0.0.0:3901"
rpc_public_addr = "127.0.0.1:3901"
rpc_secret = "$(openssl rand -hex 32)"

[s3_api]
s3_region = "garage"
api_bind_addr = "0.0.0.0:3900"
root_domain = ".s3.garage.localhost"
TOML
chmod 644 "$dir/garage.toml"
docker run -d --rm --name "$name" --security-opt label=disable -p 127.0.0.1::3900 -v "$dir/garage.toml:/etc/garage.toml:ro" \
  dxflrs/garage:v2.6.0@sha256:4b5a318fc9fe2fbec5d3af590eeafe05d83492e6411266fa0b9e215c20264013 >/dev/null
for _ in $(seq 60); do docker exec "$name" /garage status >/dev/null 2>&1 && break; sleep 1; done
g() { docker exec "$name" /garage "$@"; }
g status >/dev/null
g layout assign -z dc1 -c 1G "$(g status | awk '$1 ~ /^[0-9a-f]{16}$/ {print $1; exit}')" >/dev/null
g layout apply --version 1 >/dev/null
g key create rookery-test >/dev/null
g bucket create rookery-test >/dev/null
g bucket allow --read --write --owner rookery-test --key rookery-test >/dev/null
info=$(g key info --show-secret rookery-test)
port=$(docker port "$name" 3900/tcp | head -n1 | sed 's/.*://')
export ROOKERY_TEST_S3_ENDPOINT="localhost:$port" ROOKERY_TEST_S3_REGION=garage ROOKERY_TEST_S3_BUCKET=rookery-test
ROOKERY_TEST_S3_ACCESS_KEY=$(printf '%s\n' "$info" | sed -n 's/^Key ID:[[:space:]]*//p')
ROOKERY_TEST_S3_SECRET_KEY=$(printf '%s\n' "$info" | sed -n 's/^Secret key:[[:space:]]*//p')
export ROOKERY_TEST_S3_ACCESS_KEY ROOKERY_TEST_S3_SECRET_KEY
go test -race ./blobs/bytestore/...
