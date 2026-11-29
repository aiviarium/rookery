#!/usr/bin/env bash
# Spike 2: Nebula certificate v2 with the real nebula binary, TUN devices, in Docker.
#
#   ./run.sh           build, start the containers, run the checks, remove everything
#   KEEP=1 ./run.sh    leave the containers running (remove them with ./run.sh clean)
#   ./run.sh clean     remove the containers, the network and the image
#
# Needs Docker (containers get --cap-add NET_ADMIN --device /dev/net/tun), Go and curl.
# Nebula is the official release, checked against its SHASUM256.txt.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
NEBULA_VERSION=${NEBULA_VERSION:-v1.12.0}
CACHE=${CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/rkspike-nebula}
WORK=$(mktemp -d)
NET=rk2-net IMAGE=rk2-nebula
HOSTS=(lighthouse hub ops a b forged-group forged-net impostor narrow)
declare -A IP=([lighthouse]=192.168.242.10 [hub]=192.168.242.11 [ops]=192.168.242.12 [a]=192.168.242.21 [b]=192.168.242.22
  [forged-group]=192.168.242.31 [forged-net]=192.168.242.32 [impostor]=192.168.242.33 [narrow]=192.168.242.34)
declare -A VPN=([lighthouse]=10.42.0.1 [hub]=10.42.0.2 [ops]=10.42.0.3 [a]=10.42.1.1 [b]=10.42.1.2
  [forged-group]=10.42.1.3 [forged-net]=10.43.0.9 [impostor]=10.42.0.9 [narrow]=10.42.1.4)

clean() {
  for h in "${HOSTS[@]}"; do docker rm -f "rk2-$h" >/dev/null 2>&1 || true; done
  docker network rm $NET >/dev/null 2>&1 || true
  docker image rm $IMAGE >/dev/null 2>&1 || true
}
if [ "${1:-}" = clean ]; then clean; exit 0; fi
trap 'rm -rf "$WORK"; [ -n "${KEEP:-}" ] || clean' EXIT

pass=0 fail=0
ok() { pass=$((pass + 1)); printf 'PASS  %s\n' "$*"; }
bad() { fail=$((fail + 1)); printf 'FAIL  %s\n' "$*"; }
# expect yes|no NAME COMMAND...: the command must succeed (yes) or fail (no).
expect() {
  local want=$1 name=$2 out; shift 2
  if out=$("$@" 2>&1); then got=yes; else got=no; fi
  if [ "$got" = "$want" ]; then ok "$name: $(tr '\n' ' ' <<<"$out")"; else bad "$name: $(tr '\n' ' ' <<<"$out")"; fi
}
on() { local h=$1; shift; docker exec "rk2-$h" "$@"; }

# ---- Nebula ------------------------------------------------------------------
D=$CACHE/$NEBULA_VERSION
mkdir -p "$D"
if [ ! -x "$D/nebula" ]; then
  base=https://github.com/slackhq/nebula/releases/download/$NEBULA_VERSION
  curl -fsSL -o "$D/nebula-linux-amd64.tar.gz" "$base/nebula-linux-amd64.tar.gz"
  curl -fsSL -o "$D/SHASUM256.txt" "$base/SHASUM256.txt"
  want=$(awk '$2 == "nebula-linux-amd64.tar.gz" {print $1}' "$D/SHASUM256.txt" | head -n 1)
  have=$(sha256sum "$D/nebula-linux-amd64.tar.gz" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$have" ] || { echo "checksum mismatch for nebula $NEBULA_VERSION" >&2; exit 1; }
  tar -xzf "$D/nebula-linux-amd64.tar.gz" -C "$D" nebula nebula-cert
fi
echo "nebula $("$D/nebula" -version | awk '{print $2}')"

# ---- Certificates, configs and the library checks ------------------------------
(cd "$HERE" && go run ./gen "$WORK/out") | tee "$WORK/lib.txt"
pass=$((pass + $(grep -c '^PASS' "$WORK/lib.txt"))); fail=$((fail + $(grep -c '^FAIL' "$WORK/lib.txt" || true)))
(cd "$HERE" && CGO_ENABLED=0 go build -o "$WORK/probe" ./probe)

# nebula-cert, the CLI, against the same online CA.
cd "$WORK/out"
expect no "nebula-cert refuses a group outside the online CA" \
  "$D/nebula-cert" sign -ca-crt rookery-online.crt -ca-key rookery-online.key -name x -networks 10.42.1.99/16 -groups hub -out-crt x1.crt -out-key x1.key
expect yes "nebula-cert signs inside the online CA" \
  "$D/nebula-cert" sign -ca-crt rookery-online.crt -ca-key rookery-online.key -name x -networks 10.42.1.99/16 -groups host -out-crt x2.crt -out-key x2.key
expect no "nebula-cert has no way to make an intermediate CA (ca with -ca-crt)" \
  "$D/nebula-cert" ca -name inter -ca-crt rookery-online.crt -ca-key rookery-online.key -out-crt i.crt -out-key i.key
cd "$HERE"

# ---- Containers ----------------------------------------------------------------
cp "$D/nebula" "$WORK/nebula"
cat > "$WORK/Dockerfile" <<'EOF'
FROM ubuntu:24.04
COPY nebula probe /usr/local/bin/
CMD ["sh", "-c", "probe serve & exec nebula -config /etc/nebula/config.yml"]
EOF
docker build -q -t $IMAGE "$WORK" >/dev/null
docker network create --subnet 192.168.242.0/24 $NET >/dev/null
for h in "${HOSTS[@]}"; do
  docker create --name "rk2-$h" --network $NET --ip "${IP[$h]}" --cap-add NET_ADMIN --device /dev/net/tun $IMAGE >/dev/null
  docker cp "$WORK/out/$h/." "rk2-$h:/etc/nebula/" >/dev/null
  docker start "rk2-$h" >/dev/null
done
sleep 3

# ---- Checks --------------------------------------------------------------------
expect yes "MTU of the TUN device is 1300" sh -c "docker exec rk2-a cat /sys/class/net/nebula1/mtu | grep -x 1300"
expect yes "a -> b, both from the online CA" on a probe dial 10.42.1.2:7000
expect yes "a -> hub: online CA to offline CA, trusted side by side" on a probe dial 10.42.0.2:7000
expect yes "hub -> a: offline CA to online CA" on hub probe dial 10.42.1.1:7000
expect yes "hub -> a:7001, a rule for group hub" on hub probe dial 10.42.1.1:7001
expect no  "b -> a:7001, group host does not match" on b probe dial 10.42.1.1:7001
expect yes "ops -> a:7002, group ops with ca_name rookery-offline" on ops probe dial 10.42.1.1:7002
expect no  "forged-group (online key, group hub) -> a: refused at the handshake" on forged-group probe dial 10.42.1.1:7000
expect no  "forged-group -> lighthouse" on forged-group probe dial 10.42.0.1:7000
expect no  "forged-net (online key, 10.43.0.9) -> a" on forged-net probe dial 10.42.1.1:7000
expect yes "impostor (online CA, 10.42.0.9 in the infrastructure range) -> a: the online CA can sign it" on impostor probe dial 10.42.1.1:7000
expect no  "a -> impostor:7003, outbound rule wants group hub from the offline CA" on a probe dial 10.42.0.9:7003
expect yes "a -> hub:7003, the same rule" on a probe dial 10.42.0.2:7003
expect yes "narrow (10.42.1.4/24) -> a (10.42.1.1)" on narrow probe dial 10.42.1.1:7000
expect no  "narrow (10.42.1.4/24) -> hub (10.42.0.2): outside its certificate's network" on narrow probe dial 10.42.0.2:7000
expect no  "hub -> narrow: hub would route it, narrow's reply has no route" on hub probe dial 10.42.1.4:7000
if why=$(docker logs rk2-a 2>&1 | grep -m1 -E 'group not present on the signing ca|Invalid certificate'); then
  ok "a logged why it refused forged-group: $(cut -c1-200 <<<"$why")"; else bad "a logged no refusal of forged-group"; docker logs rk2-a 2>&1 | grep -iE 'cert|handshake' | tail -n 5; fi

# DNS from the lighthouse. Records exist for hosts that have talked to the lighthouse.
expect yes "lighthouse DNS: hub.mesh.internal" sh -c "docker exec rk2-a probe dns 10.42.0.1 hub.mesh.internal | grep -F 10.42.0.2"
expect yes "lighthouse DNS: b.mesh.internal" sh -c "docker exec rk2-a probe dns 10.42.0.1 b.mesh.internal | grep -F 10.42.1.2"
expect yes "lighthouse DNS: its own name" sh -c "docker exec rk2-a probe dns 10.42.0.1 lighthouse.mesh.internal | grep -F 10.42.0.1"
expect no  "lighthouse DNS: id.mesh.internal (a second name for the hub host) does not exist" on a probe dns 10.42.0.1 id.mesh.internal

# Blocklist reload on SIGHUP: a blocks b's certificate.
fp_b=$(awk '$1 == "b" {print $2}' "$WORK/out/fingerprints")
expect yes "before the blocklist: a -> b" on a probe dial 10.42.1.2:7000
docker exec rk2-a sed -i "s/blocklist: \[\]/blocklist: [\"$fp_b\"]/" /etc/nebula/config.yml
t0=$(date +%s%N)
docker kill -s HUP rk2-a >/dev/null
dropped=""
for _ in $(seq 1 40); do
  if docker logs rk2-a 2>&1 | grep -q 'Remote certificate is blocked'; then dropped=$(( ($(date +%s%N) - t0) / 1000000 )); break; fi
  sleep 0.25
done
if [ -n "$dropped" ]; then ok "SIGHUP: a tore down the tunnel to b after ${dropped} ms (polled every 250 ms)"; else bad "SIGHUP: a did not tear down the tunnel to b within 10 s"; fi
expect no  "after the blocklist: a -> b" on a probe dial 10.42.1.2:7000
expect no  "after the blocklist: b -> a" on b probe dial 10.42.1.1:7000
expect yes "after the blocklist: a -> hub still works" on a probe dial 10.42.0.2:7000
docker logs rk2-a 2>&1 | grep -iE 'reload|blocklist|blocked' | tail -n 5 | sed 's/^/      /'

echo
echo "$pass passed, $fail failed"
[ "$fail" = 0 ]

