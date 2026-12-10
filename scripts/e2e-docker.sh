#!/usr/bin/env bash
# Docker mode's end-to-end check (spec: rookery.setup.docker_install and
# rookery.setup.docker_edge): build this checkout's server and machine
# images, install a Compose project on this machine's Docker, and check
# that it comes up, joins a local host that makes a machine, backs up and
# restores.
#
# It is not in CI: a later testing pass runs it with `make e2e-docker`.
# Every wait has a deadline. The project is its own Compose project under
# ~/work, and the trap removes it, its volumes and network, the images it
# built and its folder whichever way the run ends.
set -euo pipefail
cd "$(dirname "$0")/.."

command -v docker >/dev/null 2>&1 || { echo "e2e-docker needs Docker" >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "e2e-docker: Docker does not answer" >&2; exit 1; }
command -v curl >/dev/null 2>&1 || { echo "e2e-docker needs curl" >&2; exit 1; }

commit=$(git rev-parse HEAD)
sha12=${commit:0:12}
arch=$(go env GOARCH)
tag="dev-$sha12"
server_image="ghcr.io/aiviarium/rookery:$tag"
machine_image="ghcr.io/aiviarium/rookery-machine:$tag"

# Its own project, so nothing here touches another Rookery install. The
# upgrader's Compose commands read the same name from its environment,
# which the project's upgrader service interpolates.
export COMPOSE_PROJECT_NAME="rk-e2e-$sha12-$$"
work="$HOME/work"
mkdir -p "$work"
dir=$(mktemp -d "$work/e2e-docker.XXXXXX")
bin="$dir/rookery"
dist="dist/rookery-linux-$arch"
sparrow_dist="dist/sparrow-linux-$arch"
made_dist=0
[ -e "$dist" ] || made_dist=1

# The edge is on loopback by default, with its ports 443 and 7443.
# tailscaled may hold 443 on its own addresses, which does not matter; a
# listener on every address or on 127.0.0.1, such as a local hub, does.
# The install names the edge: under localhost on 127.0.0.1, on sslip.io
# elsewhere, as localhost's names resolve only to 127.0.0.1.
edge=127.0.0.1 domain=localhost
if ss -lntuH 2>/dev/null | awk '{print $5}' | grep -qE '^(127\.0\.0\.1|0\.0\.0\.0|\[::\]|\*):(443|7443)$'; then
  edge=127.0.0.2 domain=127-0-0-2.sslip.io
fi

cleanup() {
  rc=$?
  trap - EXIT
  if [ "$rc" -ne 0 ] && [ -d "$dir" ]; then
    echo "--- e2e-docker: the project's services" >&2
    docker compose -f "$dir/compose.yaml" ps -a >&2 2>/dev/null || true
    echo "--- e2e-docker: server status" >&2
    "$bin" server status --docker "$dir" >&2 2>/dev/null || true
    echo "--- e2e-docker: the local host" >&2
    docker compose -f "$dir/compose.yaml" exec -T rookery rookery host list --local >&2 2>/dev/null || true
    for service in rookery host; do
      echo "--- e2e-docker: $service logs" >&2
      docker compose -f "$dir/compose.yaml" logs --tail 40 "$service" >&2 2>/dev/null || true
    done
  fi
  if [ -f "$dir/compose.yaml" ]; then
    docker compose -f "$dir/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  docker rmi -f "$server_image" "$machine_image" >/dev/null 2>&1 || true
  rm -f "${backup:-}"
  rm -rf "$dir"
  if [ "$made_dist" = 1 ]; then
    rm -f "$dist"
  fi
  rm -f "$sparrow_dist"
  if [ "$rc" -ne 0 ]; then
    echo "e2e-docker failed (exit $rc)" >&2
  fi
  exit "$rc"
}
trap cleanup EXIT

step() { printf '\n== %s\n' "$*"; }
die() { echo "e2e-docker: $*" >&2; exit 1; }

# wait_until WHAT SECONDS COMMAND... calls COMMAND until it succeeds or
# the deadline passes.
wait_until() {
  local what=$1
  local limit=$2
  local deadline=$((SECONDS + limit))
  shift 2
  while :; do
    if "$@"; then return 0; fi
    if [ "$SECONDS" -ge "$deadline" ]; then
      echo "e2e-docker: $what did not happen within $limit s" >&2
      return 1
    fi
    sleep 2
  done
}

status_ok() {
  "$bin" server status --docker "$dir" --json > "$dir/status.json" 2>/dev/null || return 1
  python3 - "$dir/status.json" <<'PY'
import json, sys
s = json.load(open(sys.argv[1]))
bad = [c for c in s.get("components", []) if not c.get("ok")]
if bad:
    for c in bad:
        print("  %s: %s %s" % (c.get("name"), c.get("state"), c.get("detail", "")), file=sys.stderr)
    sys.exit(1)
PY
}

host_connected() {
  local out
  out=$(docker compose -f "$dir/compose.yaml" exec -T rookery rookery host list --local --json 2>/dev/null) || return 1
  python3 - "$out" <<'PY'
import json, sys
try:
    hosts = json.loads(sys.argv[1])
except Exception:
    sys.exit(1)
sys.exit(0 if any(h.get("name") == "local" and h.get("state") == "online" for h in hosts) else 1)
PY
}

restart_counts() {
  docker ps -aq --filter "label=com.docker.compose.project=$COMPOSE_PROJECT_NAME" |
    xargs -r docker inspect -f '{{.Name}} {{.RestartCount}}' | sort
}

step "Build the server binary and its images"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
  -ldflags "-s -w -X main.version=0.0.0-dev+$sha12 -X main.commit=$commit" \
  -o "$dist" ./rookery/cmd/rookery
cp "$dist" "$bin"
chmod 0755 "$bin"
# The hub is built from the Sparrow checkout this one builds against
# (sparrow.rev), as the server binary is: a Sparrow release may predate
# what this checkout needs of it.
GOWORK=${GOWORK:-$(scripts/go-work)} CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w" \
  -o "$sparrow_dist" github.com/aiviarium/sparrow/go/cmd/sparrow
docker build -f docker/rookery.Dockerfile --build-arg SPARROW_VERSION=dist -t "$server_image" . >/dev/null
docker build -f rookery/machine/image/Dockerfile --target machine -t "$machine_image" rookery/machine/image >/dev/null

step "Install the project with its edge on $edge"
"$bin" server install --docker --dir "$dir" --local-host \
  --edge-address "$edge" --admin-email admin@example.test --yes

step "Check its status"
wait_until "the project to be healthy" 180 status_ok || die "the project is unhealthy after the install"

step "Check that nothing restarts"
before=$(restart_counts)
sleep 15
after=$(restart_counts)
[ "$before" = "$after" ] || die "a service restarted within 15 s:"$'\n'"$before"$'\n'"$after"

step "Check that no identity containers run"
# The sign-in is serve's own: the project has the one rookery service and
# the local host, and nothing else (rookery.setup.docker.docker_install).
services=$(docker compose -f "$dir/compose.yaml" config --services | sort | tr '\n' ' ')
[ "$services" = "host postgres rookery " ] || die "the project's services are: $services"
# No container is given the Docker socket (rookery.setup.docker.docker_no_socket).
if docker compose -f "$dir/compose.yaml" config | grep -q docker.sock; then
  die "a service mounts the Docker socket"
fi

step "Check the parts in the one container"
# rookery server run keeps the hub and rookery serve, and starts one that
# stops again (rookery.setup.docker.docker_one_process).
parts() { docker compose -f "$dir/compose.yaml" exec -T rookery rookery server run --parts; }
parts | python3 -c 'import json,sys; p={x["name"]: x for x in json.load(sys.stdin)}; sys.exit(0 if set(p)=={"hub","serve"} and all(x["running"] for x in p.values()) else 1)' ||
  die "the parts are not hub and serve, running"
hub_pid=$(parts | python3 -c 'import json,sys; print({x["name"]: x for x in json.load(sys.stdin)}["hub"]["pid"])')
docker compose -f "$dir/compose.yaml" exec -T rookery sh -c "kill $hub_pid" || die "the hub's process $hub_pid could not be stopped"
hub_back() { parts | python3 -c 'import json,sys; p={x["name"]: x for x in json.load(sys.stdin)}; sys.exit(0 if p["hub"]["running"] and p["hub"]["restarts"]>=1 else 1)'; }
wait_until "the hub to start again" 60 hub_back || die "the hub did not start again"
wait_until "the project to be healthy again" 120 status_ok || die "the project is unhealthy after the hub stopped"

step "Check the local host"
wait_until "the local host to connect" 120 host_connected || die "the local host did not connect"

step "Make a machine on the local nest"
# A fresh install makes machines with no further step: the local host is
# a nest whose Docker engine makes them (rookery.setup.docker_local_nest).
rk() { docker compose -f "$dir/compose.yaml" exec -T rookery rookery --local "$@"; }
provisioner_ready() { rk provisioner list 2>/dev/null | grep -q "docker/container"; }
wait_until "the local nest's provisioner" 120 provisioner_ready || die "the local host offers no docker/container provisioner"
rk machine create box1 --provisioner docker/container --type managed || die "the local nest could not make a machine"
machine_host_online() { rk host list --json 2>/dev/null | python3 -c 'import json,sys; sys.exit(0 if any(h.get("name")=="box1" and h.get("state")=="online" for h in json.load(sys.stdin)) else 1)'; }
wait_until "box1 online" 120 machine_host_online || die "box1 did not join"
rk machine exec box1 -- true || die "a command in box1 failed"
rk machine delete box1 || die "box1 could not be removed"

step "Check the edge"
curl --fail --silent --show-error --cacert "$dir/ca.pem" \
  --resolve "id.$domain:443:$edge" "https://id.$domain/.well-known/openid-configuration" -o /dev/null
curl --fail --silent --show-error --insecure \
  --resolve "hub.$domain:7443:$edge" "https://hub.$domain:7443/sparrow/auth" -o /dev/null

step "Back up"
"$bin" server backup --docker "$dir" --out "$dir/b.tar.gz"
listing=$(tar tzf "$dir/b.tar.gz")
# The sign-in's accounts are in the database, whose dump the archive holds;
# no identity database or container goes with it.
if ! printf '%s\n' "$listing" | grep -qx 'state/store.dump' || printf '%s\n' "$listing" | grep -q '^identity/'; then
  echo "e2e-docker: the backup holds:" >&2
  printf '%s\n' "$listing" >&2
  die "the backup holds no database dump, or an identity folder"
fi

# This release runs no mesh, so there is none to back up.
if printf '%s\n' "$listing" | grep -q '^mesh/' || tar xzOf "$dir/b.tar.gz" manifest.json | grep -q '"offline_ca"'; then
  die "the backup holds a mesh"
fi
backup="$work/e2e-backup-$sha12-$$.tar.gz"
mv "$dir/b.tar.gz" "$backup"

step "Install a second, fresh project"
# The first project stops, so the second can have the same ports: the
# backup is all that carries over.
docker compose -f "$dir/compose.yaml" down -v --remove-orphans >/dev/null || die "the first project did not stop"
rm -rf "$dir"
dir=$(mktemp -d "$work/e2e-docker.XXXXXX")
bin="$dir/rookery"
cp "$dist" "$bin"
chmod 0755 "$bin"
"$bin" server install --docker --dir "$dir" --local-host \
  --edge-address "$edge" --admin-email admin@example.test --yes
wait_until "the second project to be healthy" 180 status_ok || die "the second project is unhealthy after the install"

step "Install again"
"$bin" server install --docker --dir "$dir" --local-host \
  --edge-address "$edge" --admin-email admin@example.test --yes
wait_until "the installed server to be healthy" 180 status_ok || die "the server is unhealthy after a second install"

step "Restore the first project's backup onto it, and check its status"
"$bin" server restore --docker "$dir" "$backup" --force
wait_until "the restored server to be healthy" 180 status_ok || die "the restored server is unhealthy"
# The restored server has no mesh, and its seal key is the archive's.
if docker compose -f "$dir/compose.yaml" exec -T rookery test -e /etc/rookery/mesh; then
  die "the restored server has a mesh directory"
fi
docker compose -f "$dir/compose.yaml" exec -T rookery cat /var/lib/rookery/secrets/seal.key > "$dir/key"
tar xzOf "$backup" secrets/seal.key > "$dir/archive-key"
cmp -s "$dir/key" "$dir/archive-key" || die "the seal key was not restored"

step "Uninstall, keeping the volumes, and install into the folder again"
# rookery.setup.docker.docker_uninstall: the containers go, the volumes
# and folder stay, and an install finds the server as it was.
"$bin" server uninstall --docker "$dir"
[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$COMPOSE_PROJECT_NAME")" ] || die "containers are left after the uninstall"
"$bin" server install --docker --dir "$dir" --local-host \
  --edge-address "$edge" --admin-email admin@example.test --yes
wait_until "the server to be healthy after the uninstall" 180 status_ok || die "the server is unhealthy after an uninstall and an install"
docker compose -f "$dir/compose.yaml" exec -T rookery cat /var/lib/rookery/secrets/seal.key > "$dir/key"
cmp -s "$dir/key" "$dir/archive-key" || die "the install after the uninstall did not find the server as it was"

echo
echo "e2e-docker passed."
