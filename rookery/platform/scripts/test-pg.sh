#!/usr/bin/env bash
# Every test of the platform and of Rookery's store on Postgres, in a
# throwaway container on a free port.
# Needs Docker; says so and skips without it.
set -euo pipefail
cd "$(dirname "$0")/.."
if ! { command -v docker >/dev/null && docker info >/dev/null 2>&1; }; then echo "skip: the tests on Postgres need Docker"; exit 0; fi
name="rookery-test-pg-$$"
work=$(mktemp -d)
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
docker run -d --rm --name "$name" -e POSTGRES_USER=rookery -e POSTGRES_PASSWORD=rookery-test \
  -p 127.0.0.1::5432 postgres:17-alpine -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null
# Over TCP: the image's first start answers on its socket while it initialises, then restarts.
for _ in $(seq 60); do docker exec "$name" pg_isready -h 127.0.0.1 -U rookery -q && break; sleep 0.5; done
docker exec "$name" pg_isready -h 127.0.0.1 -U rookery -q || { echo "Postgres did not start within 30 s" >&2; exit 1; }
port=$(docker port "$name" 5432/tcp | head -n1 | sed 's/.*://')
ROOKERY_TEST_POSTGRES="postgres://rookery:rookery-test@127.0.0.1:$port/postgres?sslmode=disable" \
  go test -p "${TEST_PARALLEL:-4}" -race -timeout 5m ./... ../store/...
# The tests of dumps need pg_dump, pg_restore and psql of the server's own release, which its
# container has: they run there, as binaries that need no libc.
for pkg in dbdump backup upgrade; do
  CGO_ENABLED=0 go test -c -o "$work/$pkg.test" "../$pkg"
  docker cp "$work/$pkg.test" "$name:/$pkg.test"
  docker exec -e ROOKERY_TEST_PG_TOOLS=1 -e "ROOKERY_TEST_POSTGRES=postgres://rookery:rookery-test@127.0.0.1:5432/postgres?sslmode=disable" \
    "$name" "/$pkg.test" -test.timeout 5m
done
