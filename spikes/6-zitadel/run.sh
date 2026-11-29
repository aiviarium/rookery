#!/usr/bin/env bash
# Spike 6, end to end: Zitadel v4 behind https://id.mesh.internal on a Docker
# network, set up by the Go prototype (twice: the second run must change
# nothing), then test users signed in through the login pages and their
# tokens checked by Sparrow's web.OIDCAuthenticator.
#
#   ./run.sh              everything, then removes what it made
#   KEEP=1 ./run.sh       leaves the containers running (./run.sh down removes them)
#   ./run.sh down         removes containers, network and volumes
#
# Needs Docker, Go and Chrome (CHROME=/path/to/chrome to pick one).
# Everything it makes is named rk6-*. Host port 48443 maps to the proxy's 443.
set -euo pipefail
cd "$(dirname "$0")"
HERE=$PWD
WORK=${WORK:-${TMPDIR:-/tmp}/rk6-work}
ZV=${ZITADEL_VERSION:-v4.20.1}
PORT=${RK6_PORT:-48443}
NET=rk6-net

down() {
  docker rm -f rk6-setup rk6-proxy rk6-login rk6-zitadel rk6-postgres >/dev/null 2>&1 || true
  docker network rm $NET >/dev/null 2>&1 || true
  docker volume rm rk6-pg rk6-bootstrap >/dev/null 2>&1 || true
}
if [ "${1:-}" = down ]; then down; rm -rf "$WORK"; echo removed; exit 0; fi

ms() { date +%s%3N; }
mkdir -p "$WORK/bin"
CGO_ENABLED=0 go build -o "$WORK/bin/spike" .
"$WORK/bin/spike" ca "$WORK"
[ -s "$WORK/masterkey" ] || openssl rand -hex 16 > "$WORK/masterkey"
[ -s "$WORK/pgpass" ] || openssl rand -hex 16 > "$WORK/pgpass"
[ -s "$WORK/iampass" ] || echo "Rk-$(openssl rand -hex 8)-Aa1!" > "$WORK/iampass"

docker network inspect $NET >/dev/null 2>&1 || docker network create $NET >/dev/null
T0=$(ms)
docker run -d --name rk6-postgres --network $NET --network-alias postgres \
  -e POSTGRES_USER=zitadel -e POSTGRES_PASSWORD="$(cat "$WORK/pgpass")" -e POSTGRES_DB=zitadel \
  -v rk6-pg:/var/lib/postgresql/data \
  --health-cmd 'pg_isready -U zitadel' --health-interval 2s postgres:17-alpine >/dev/null
until [ "$(docker inspect -f '{{.State.Health.Status}}' rk6-postgres)" = healthy ]; do sleep 1; done

URL=https://id.mesh.internal
docker run -d --name rk6-zitadel --network $NET --network-alias zitadel --user 0 \
  -e ZITADEL_MASTERKEY="$(cat "$WORK/masterkey")" \
  -e ZITADEL_PORT=8080 -e ZITADEL_TLS_ENABLED=false \
  -e ZITADEL_EXTERNALDOMAIN=id.mesh.internal -e ZITADEL_EXTERNALPORT=443 -e ZITADEL_EXTERNALSECURE=true \
  -e ZITADEL_DATABASE_POSTGRES_DSN="postgresql://zitadel:$(cat "$WORK/pgpass")@postgres:5432/zitadel?sslmode=disable" \
  -e ZITADEL_FIRSTINSTANCE_ORG_NAME=Instance \
  -e ZITADEL_FIRSTINSTANCE_ORG_HUMAN_USERNAME=iam-admin \
  -e ZITADEL_FIRSTINSTANCE_ORG_HUMAN_PASSWORD="$(cat "$WORK/iampass")" \
  -e ZITADEL_FIRSTINSTANCE_ORG_HUMAN_PASSWORDCHANGEREQUIRED=false \
  -e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_USERNAME=rookery-setup \
  -e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_NAME="Rookery setup" \
  -e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINEKEY_TYPE=1 \
  -e ZITADEL_FIRSTINSTANCE_MACHINEKEYPATH=/zitadel/bootstrap/setup-key.json \
  -e ZITADEL_FIRSTINSTANCE_LOGINCLIENTPATPATH=/zitadel/bootstrap/login-client.pat \
  -e ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_USERNAME=login-client \
  -e ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_NAME="Login client" \
  -e ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_PAT_EXPIRATIONDATE=2099-01-01T00:00:00Z \
  -e ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_REQUIRED=true \
  -e ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_BASEURI=$URL/ui/v2/login/ \
  -e ZITADEL_OIDC_DEFAULTLOGINURLV2="$URL/ui/v2/login/login?authRequest=" \
  -e ZITADEL_OIDC_DEFAULTLOGOUTURLV2="$URL/ui/v2/login/logout?post_logout_redirect=" \
  -e ZITADEL_SAML_DEFAULTLOGINURLV2="$URL/ui/v2/login/login?samlRequest=" \
  -v rk6-bootstrap:/zitadel/bootstrap \
  ghcr.io/zitadel/zitadel:$ZV start-from-init --masterkeyFromEnv >/dev/null
until docker exec rk6-zitadel /app/zitadel ready >/dev/null 2>&1; do sleep 1; done
T1=$(ms)

docker run -d --name rk6-login --network $NET --network-alias zitadel-login --user 0 \
  -e ZITADEL_API_URL=http://zitadel:8080 -e NEXT_PUBLIC_BASE_PATH=/ui/v2/login \
  -e ZITADEL_SERVICE_USER_TOKEN_FILE=/zitadel/bootstrap/login-client.pat \
  -e ZITADEL_SESSION_COOKIE_SECRET="$(openssl rand -hex 24)" \
  -e CUSTOM_REQUEST_HEADERS=Host:id.mesh.internal,X-Forwarded-Proto:https \
  -v rk6-bootstrap:/zitadel/bootstrap:ro ghcr.io/zitadel/zitadel-login:$ZV >/dev/null
# The stable name: the proxy is id.mesh.internal on the network (as the
# lighthouse's DNS would answer on the mesh), with the mesh CA's leaf.
# Files go in with docker cp, not bind mounts, which SELinux hosts refuse.
docker create --name rk6-proxy --network $NET --network-alias id.mesh.internal \
  -p 127.0.0.1:$PORT:443 caddy:2.11.8-alpine >/dev/null
docker cp "$HERE/Caddyfile" rk6-proxy:/etc/caddy/Caddyfile
docker cp "$WORK/certs" rk6-proxy:/certs
docker start rk6-proxy >/dev/null
until curl -sf --cacert "$WORK/certs/ca.pem" --resolve id.mesh.internal:443:127.0.0.1 --connect-to id.mesh.internal:443:127.0.0.1:$PORT \
      $URL/.well-known/openid-configuration -o /dev/null; do sleep 1; done
until curl -sf --cacert "$WORK/certs/ca.pem" --connect-to id.mesh.internal:443:127.0.0.1:$PORT $URL/ui/v2/login/healthy -o /dev/null; do sleep 1; done
T2=$(ms)
echo "zitadel ready after $((T1 - T0)) ms (empty database), login pages and proxy after $((T2 - T0)) ms"
curl -s --cacert "$WORK/certs/ca.pem" --connect-to id.mesh.internal:443:127.0.0.1:$PORT $URL/.well-known/openid-configuration > "$WORK/discovery.json"

until docker cp rk6-zitadel:/zitadel/bootstrap/setup-key.json - 2>/dev/null | tar -xO > "$WORK/setup-key.json" && [ -s "$WORK/setup-key.json" ]; do sleep 1; done

# The setup runs inside the Docker network, where id.mesh.internal is the
# proxy by name (a static binary in the caddy image, which is Alpine).
insetup() {
  docker rm -f rk6-setup >/dev/null 2>&1 || true
  docker create --name rk6-setup --network $NET --entrypoint /work/bin/spike caddy:2.11.8-alpine setup /work >/dev/null
  docker cp "$WORK/." rk6-setup:/work
  docker start -a rk6-setup
  docker cp rk6-setup:/work/state.json "$WORK/state.json"
  docker rm rk6-setup >/dev/null
}
echo "== setup, first run"; insetup
echo "== setup, second run"; insetup | tee "$WORK/setup2.txt"
grep -q '^nothing changed' "$WORK/setup2.txt" || { echo "second run changed something" >&2; exit 1; }

echo "== check (on the host, id.mesh.internal dialed at 127.0.0.1:$PORT)"
RK6_ADDR=127.0.0.1:$PORT "$WORK/bin/spike" check "$WORK"

[ "${KEEP:-0}" = 1 ] || down
