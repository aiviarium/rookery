#!/usr/bin/env bash
# Spike 4 on an Incus bridge: the same measurements as run.sh, with the three machines as
# unprivileged Incus containers (or the node as a VM, NODE_VM=1) on the bridge rkspike0.
#
#   sg incus-admin -c ./run-incus.sh          everything, then delete the instances
#   KEEP=1 ...                                keep them (./run-incus.sh clean deletes them)
#
# It uses the bridge rkspike0, the profile rkspike and the image rkspike-ubuntu-24.04 that
# spikes/3-incus-tun/run.sh creates (run that first, or `run.sh` there creates them on its first
# run). Static addresses on 10.77.0.0/24, as in spike 3, because firewalld here puts the bridge
# in its public zone and DHCP does not reach dnsmasq.
# Env: MB, N, MTUS, DELAYS as in run.sh; NODE_VM=1 runs the node in a VM.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
NEBULA_VERSION=${NEBULA_VERSION:-v1.12.0}
CACHE=${CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/rkspike-nebula}
MB=${MB:-256} N=${N:-2000}
MTUS=${MTUS:-"1300 1220"}
DELAYS=${DELAYS:-"0 10ms"}
IMAGE=${IMAGE:-rkspike-ubuntu-24.04} VMIMAGE=${VMIMAGE:-rkspike-ubuntu-24.04-vm} PROFILE=rkspike
WORK=$(mktemp -d)
NAMES=(rkspike4-lh rkspike4-hub rkspike4-node)
clean() { for i in "${NAMES[@]}"; do incus delete -f "$i" >/dev/null 2>&1 || true; done; }
if [ "${1:-}" = clean ]; then clean; exit 0; fi
trap 'rm -rf "$WORK"; [ -n "${KEEP:-}" ] || clean' EXIT
incus profile show $PROFILE >/dev/null 2>&1 || { echo "profile $PROFILE is missing: run spikes/3-incus-tun/run.sh first" >&2; exit 2; }

D=$CACHE/$NEBULA_VERSION
[ -x "$D/nebula" ] || { echo "no nebula in $D: run ./run.sh once (it downloads and checks it)" >&2; exit 2; }
(cd "$HERE" && CGO_ENABLED=0 go build -o "$WORK/bench" ./bench)

declare -A UNDER=([rkspike4-lh]=10.77.0.41 [rkspike4-hub]=10.77.0.42 [rkspike4-node]=10.77.0.43)
declare -A VPN=([rkspike4-lh]=10.42.0.1 [rkspike4-hub]=10.42.0.2 [rkspike4-node]=10.42.1.1)
launch() { # NAME ARGS... (incus launch can fail to return here; see spike 3)
  local name=$1; shift
  timeout 120 incus launch "$@" "$name" -q || [ "$(incus list "^$name\$" -c s -f csv)" = RUNNING ] || { echo "launch $name failed" >&2; exit 1; }
}
clean
launch rkspike4-lh "$IMAGE" -p $PROFILE
launch rkspike4-hub "$IMAGE" -p $PROFILE
if [ -n "${NODE_VM:-}" ]; then
  incus image show $VMIMAGE >/dev/null 2>&1 || incus image copy images:ubuntu/24.04 local: --vm --alias $VMIMAGE -q
  launch rkspike4-node "$VMIMAGE" --vm -p $PROFILE -c limits.cpu=4 -c limits.memory=2GiB
  for _ in $(seq 1 90); do incus exec rkspike4-node -- true 2>/dev/null && break; sleep 2; done
else
  launch rkspike4-node "$IMAGE" -p $PROFILE
fi
for i in "${NAMES[@]}"; do
  cat > "$WORK/net.yaml" <<EOF
network:
  version: 2
  ethernets:
    lan:
      match: {name: "e*"}
      dhcp4: false
      addresses: [${UNDER[$i]}/24]
      routes: [{to: default, via: 10.77.0.1}]
EOF
  incus exec "$i" -- sh -c 'rm -f /etc/netplan/*.yaml'
  incus file push --mode 0600 "$WORK/net.yaml" "$i/etc/netplan/50-rkspike.yaml"
  incus exec "$i" -- netplan apply 2>/dev/null
  incus exec "$i" -- mkdir -p /etc/nebula
  incus file push --mode 0755 "$D/nebula" "$i/usr/local/bin/nebula"
  incus file push --mode 0755 "$WORK/bench" "$i/usr/local/bin/bench"
done

cd "$WORK"
"$D/nebula-cert" ca -name spike4 -version 2 -duration 48h -out-crt ca.crt -out-key ca.key
for i in "${NAMES[@]}"; do "$D/nebula-cert" sign -name "$i" -networks "${VPN[$i]}/16" -out-crt "$i.crt" -out-key "$i.key"; done
sleep 2 # a VM's clock may run a second behind (spike 3)

start() { # MTU INITIAL
  local mtu=$1 initial=${2:-} lh
  for i in "${NAMES[@]}"; do
    if [ "$i" = rkspike4-lh ]; then lh='am_lighthouse: true'; else lh='hosts: ["10.42.0.1"], interval: 5'; fi
    cat > "$WORK/$i.yml" <<EOF
pki: {ca: /etc/nebula/ca.crt, cert: /etc/nebula/host.crt, key: /etc/nebula/host.key}
static_host_map: {"10.42.0.1": ["10.77.0.41:4242"]}
lighthouse: {$lh}
listen: {host: 0.0.0.0, port: 4242}
tun: {dev: nebula1, mtu: $mtu}
logging: {level: warning}
firewall:
  outbound: [{port: any, proto: any, host: any}]
  inbound: [{port: any, proto: any, host: any}]
EOF
    incus file push "$WORK/ca.crt" "$i/etc/nebula/ca.crt"
    incus file push "$WORK/$i.crt" "$i/etc/nebula/host.crt"
    incus file push --mode 0600 "$WORK/$i.key" "$i/etc/nebula/host.key"
    incus file push "$WORK/$i.yml" "$i/etc/nebula/config.yml"
    incus exec "$i" -- sh -c 'systemctl stop rkbench rksink nebula 2>/dev/null; systemctl reset-failed rkbench rksink nebula 2>/dev/null; true'
    incus exec "$i" -- systemd-run -q --unit nebula --collect /usr/local/bin/nebula -config /etc/nebula/config.yml
  done
  for _ in $(seq 1 50); do incus exec rkspike4-hub -- ip -br addr show nebula1 2>/dev/null | grep -q 10.42.0.2 && break; sleep 0.1; done
  incus exec rkspike4-hub -- systemd-run -q --unit rkbench --collect --setenv=QUIC_INITIAL="$initial" sh -c 'bench hub 10.42.0.2 > /tmp/hash 2>/tmp/hub.log'
  HASH=""
  for _ in $(seq 1 100); do HASH=$(incus exec rkspike4-hub -- cat /tmp/hash 2>/dev/null || true); [ -n "$HASH" ] && break; sleep 0.1; done
  [ -n "$HASH" ] || { incus exec rkspike4-hub -- cat /tmp/hub.log; exit 1; }
  INITIAL=$initial
}
node() { # URL
  incus exec rkspike4-node -- sh -c 'systemctl stop rkbench 2>/dev/null; rm -f /tmp/node.out; true'
  incus exec rkspike4-node -- systemd-run -q --unit rkbench --collect --setenv=QUIC_INITIAL="$INITIAL" sh -c "bench node $1 $HASH > /tmp/node.out 2>&1"
  for _ in $(seq 1 200); do out=$(incus exec rkspike4-node -- cat /tmp/node.out 2>/dev/null || true); [ -n "$out" ] && break; sleep 0.1; done
  echo "$out"
}
client() { incus exec rkspike4-hub -- env QUIC_INITIAL="$INITIAL" bench client "$1" "$HASH" "$N" "$MB" "${2:-}"; }
WT=https://10.42.0.2:4433/sparrow/wt WS=ws://10.42.0.2:4434/
kind=container; [ -n "${NODE_VM:-}" ] && kind=VM

echo "== Incus bridge rkspike0, node in a $kind: QUIC's 1200-byte minimum"
for mtu in $MTUS; do
  for initial in "" 1200 1252; do
    start "$mtu" "$initial"
    echo "tun.mtu $mtu (UDP payload up to $((mtu - 28))), InitialPacketSize ${initial:-default (1280)}: $(node $WT | head -n 1)"
  done
done

echo
echo "== Incus bridge, node in a $kind, tun.mtu 1300, InitialPacketSize 1252 ($N unary calls, a $MB MiB download node -> hub -> client)"
start 1300 1252
incus exec rkspike4-node -- systemd-run -q --unit rksink --collect bench sink 10.42.1.1:5000
sleep 0.3
for delay in $DELAYS; do
  if [ "$delay" != 0 ]; then
    incus exec rkspike4-node -- sh -c "tc qdisc replace dev \$(ip -o route show default | cut -d' ' -f5) root netem delay $delay" || {
      echo "delay $delay: skipped, netem is not available in the node"; continue; }
  fi
  echo "delay $delay added to the round trip, plain TCP over Nebula (baseline): $(incus exec rkspike4-hub -- bench fetch 10.42.1.1:5000 "$MB")"
  for binding in webtransport websocket; do
    url=$WT; [ $binding = websocket ] && url=$WS
    node $url >/dev/null
    for credit in "" 8388608; do
      echo "delay $delay added to the round trip, $binding, credit ${credit:-default}: $(client $url $credit)"
    done
  done
  incus exec rkspike4-node -- sh -c "tc qdisc del dev \$(ip -o route show default | cut -d' ' -f5) root" >/dev/null 2>&1 || true
done
