#!/usr/bin/env bash
# Spike 4: Sparrow's WebTransport and WebSocket between a hub and a node over real Nebula
# (TUN devices) in Docker containers on a Docker bridge.
#
#   ./run.sh              everything below, then remove the containers, network and images
#   KEEP=1 ./run.sh       leave them (remove with ./run.sh clean)
#   ./run.sh clean
#
# Containers on the network rk4-net: rk4-lighthouse (10.42.0.1), rk4-hub (10.42.0.2: the hub and
# the measuring client), rk4-node (10.42.1.1: node "bench", dialing in). The measured hop is
# hub <-> node over Nebula; the client reaches the hub on its own machine.
# Env: MB (download size, default 256), N (unary calls, default 2000), MTUS (tun.mtu values to
# try for the QUIC minimum, default "1300 1240 1220"), DELAYS (netem delay on the node's
# outgoing underlay, so added once to each round trip, default "0 1ms 10ms").
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
NEBULA_VERSION=${NEBULA_VERSION:-v1.12.0}
CACHE=${CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/rkspike-nebula}
MB=${MB:-256} N=${N:-2000}
MTUS=${MTUS:-"1300 1240 1220"}
DELAYS=${DELAYS:-"0 1ms 10ms"}
NET=rk4-net IMAGE=rk4-bench
WORK=$(mktemp -d)
clean() {
  for h in lighthouse hub node; do docker rm -f "rk4-$h" >/dev/null 2>&1 || true; done
  docker network rm $NET >/dev/null 2>&1 || true
  docker image rm $IMAGE rk4-base >/dev/null 2>&1 || true
}
if [ "${1:-}" = clean ]; then clean; exit 0; fi
trap 'rm -rf "$WORK"; [ -n "${KEEP:-}" ] || clean' EXIT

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

# Certificates with the CLI, one CA.
cd "$WORK"
"$D/nebula-cert" ca -name spike4 -version 2 -duration 48h -out-crt ca.crt -out-key ca.key
declare -A VPN=([lighthouse]=10.42.0.1 [hub]=10.42.0.2 [node]=10.42.1.1)
declare -A IP=([lighthouse]=192.168.244.10 [hub]=192.168.244.11 [node]=192.168.244.21)
for h in lighthouse hub node; do
  "$D/nebula-cert" sign -ca-crt ca.crt -ca-key ca.key -name "$h" -networks "${VPN[$h]}/16" -out-crt "$h.crt" -out-key "$h.key"
done
config() { # HOST MTU
  local h=$1 mtu=$2 lh
  if [ "$h" = lighthouse ]; then lh='  am_lighthouse: true'; else lh=$'  hosts: ["10.42.0.1"]\n  interval: 5'; fi
  cat <<EOF
pki: {ca: /etc/nebula/ca.crt, cert: /etc/nebula/host.crt, key: /etc/nebula/host.key}
static_host_map: {"10.42.0.1": ["192.168.244.10:4242"]}
lighthouse:
$lh
listen: {host: 0.0.0.0, port: 4242}
tun: {dev: nebula1, mtu: $mtu}
logging: {level: warning}
firewall:
  outbound: [{port: any, proto: any, host: any}]
  inbound: [{port: any, proto: any, host: any}]
EOF
}

(cd "$HERE" && CGO_ENABLED=0 go build -o "$WORK/bench" ./bench)
cp "$D/nebula" "$WORK/nebula"
mkdir -p "$WORK/base" && printf 'FROM ubuntu:24.04\nRUN apt-get update -qq && apt-get install -y -qq --no-install-recommends iproute2 >/dev/null && rm -rf /var/lib/apt/lists/*\n' > "$WORK/base/Dockerfile"
docker build -q -t rk4-base "$WORK/base" >/dev/null
printf 'FROM rk4-base\nCOPY nebula bench /usr/local/bin/\nCMD ["nebula", "-config", "/etc/nebula/config.yml"]\n' > "$WORK/Dockerfile"
docker build -q -t $IMAGE -f "$WORK/Dockerfile" "$WORK" >/dev/null
docker network create --subnet 192.168.244.0/24 $NET >/dev/null

start() { # MTU INITIAL: (re)start the three containers with that tun.mtu and QUIC InitialPacketSize
  local mtu=$1 initial=${2:-}
  for h in lighthouse hub node; do
    docker rm -f "rk4-$h" >/dev/null 2>&1 || true
    docker create --name "rk4-$h" --network $NET --ip "${IP[$h]}" --cap-add NET_ADMIN --device /dev/net/tun -e QUIC_INITIAL="$initial" $IMAGE >/dev/null
    mkdir -p "$WORK/$h" && cp ca.crt "$WORK/$h/ca.crt" && cp "$h.crt" "$WORK/$h/host.crt" && cp "$h.key" "$WORK/$h/host.key"
    config "$h" "$mtu" > "$WORK/$h/config.yml"
    docker cp "$WORK/$h/." "rk4-$h:/etc/nebula/" >/dev/null
    docker start "rk4-$h" >/dev/null
  done
  for _ in $(seq 1 50); do docker exec rk4-hub ip -br addr show nebula1 2>/dev/null | grep -q 10.42.0.2 && break; sleep 0.1; done
  docker exec -d rk4-hub sh -c 'bench hub 10.42.0.2 > /tmp/hash 2>/tmp/hub.log'
  for _ in $(seq 1 100); do HASH=$(docker exec rk4-hub cat /tmp/hash 2>/dev/null || true); [ -n "$HASH" ] && break; sleep 0.1; done
  [ -n "$HASH" ] || { docker exec rk4-hub cat /tmp/hub.log; exit 1; }
}
node() { # URL: start node "bench" dialing in; prints its dial result
  docker exec rk4-node pkill -f 'bench node' >/dev/null 2>&1 || true
  docker exec -d rk4-node sh -c "bench node $1 $HASH > /tmp/node.out 2>&1"
  for _ in $(seq 1 200); do out=$(docker exec rk4-node cat /tmp/node.out 2>/dev/null || true); [ -n "$out" ] && break; sleep 0.1; done
  echo "$out"
}
client() { docker exec rk4-hub bench client "$1" "$HASH" "$N" "$MB" "${2:-}"; }
WT=https://10.42.0.2:4433/sparrow/wt WS=ws://10.42.0.2:4434/

echo "== QUIC's 1200-byte minimum: node dial-in over WebTransport at each tun.mtu and QUIC InitialPacketSize"
for mtu in $MTUS; do
  for initial in "" 1200 1252 1272 1273; do
    start "$mtu" "$initial"
    r=$(node $WT | head -n 1)
    echo "tun.mtu $mtu (UDP payload up to $((mtu - 28))), InitialPacketSize ${initial:-default (1280)}: $r"
  done
done

echo
echo "== Latency and throughput at tun.mtu 1300, InitialPacketSize 1252 ($N unary calls of 64 bytes, a $MB MiB download node -> hub -> client)"
start 1300 1252
docker exec rk4-node sh -c 'cat /sys/class/net/nebula1/mtu' | sed 's/^/node nebula1 mtu: /'
docker exec -d rk4-node sh -c 'bench sink 10.42.1.1:5000'
sleep 0.3
for delay in $DELAYS; do
  if [ "$delay" != 0 ]; then
    docker exec rk4-node tc qdisc replace dev eth0 root netem delay "$delay" || {
      echo "delay $delay: skipped, netem is not available (the host has not loaded sch_netem; run-incus.sh with NODE_VM=1 has its own kernel)"; continue; }
  fi
  echo "delay $delay added to the round trip (netem on the node's eth0), plain TCP over Nebula (baseline): $(docker exec rk4-hub bench fetch 10.42.1.1:5000 "$MB")"
  for binding in webtransport websocket; do
    url=$WT; [ $binding = websocket ] && url=$WS
    node $url >/dev/null
    for credit in "" 8388608; do
      r=$(client $url $credit)
      echo "delay $delay added to the round trip (netem on the node's eth0), $binding, credit ${credit:-default}: $r"
    done
  done
  docker exec rk4-node tc qdisc del dev eth0 root >/dev/null 2>&1 || true
done
