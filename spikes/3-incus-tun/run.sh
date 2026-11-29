#!/usr/bin/env bash
# Spike 3: Nebula with a TUN device in unprivileged Incus containers and in an Incus VM.
#
#   ./run.sh            run everything, print a PASS/FAIL line per check, delete the instances
#   KEEP=1 ./run.sh     keep the instances afterwards (delete with ./run.sh clean)
#   ./run.sh clean      delete the instances (the bridge and profile stay)
#   ./run.sh purge      delete the instances, the profile rkspike and the bridge rkspike0
#
# It needs incus access (the incus-admin group; in a shell that predates joining it,
# run `sg incus-admin -c ./run.sh`), curl, sha256sum, tar and awk. No root.
#
# Instances: rkspike3-c1 (container, lighthouse), rkspike3-c2 (container), rkspike3-v1 (VM),
# all on the profile rkspike: a root disk on pool default, a NIC on bridge rkspike0 and
# /dev/net/tun as a unix-char device. Addresses are static, because on a host whose firewalld
# puts an unknown bridge into the "public" zone, DHCP from the instances never reaches dnsmasq
# (see README.md). Nothing here needs the internet inside the instances.
set -euo pipefail

NEBULA_VERSION=${NEBULA_VERSION:-v1.12.0}
POOL=${POOL:-default}
BR=rkspike0 PROFILE=rkspike
REMOTE_IMAGE=${REMOTE_IMAGE:-images:ubuntu/24.04}
IMAGE=rkspike-ubuntu-24.04 VMIMAGE=rkspike-ubuntu-24.04-vm
MTU=${MTU:-1300}
MB=${MB:-1024}                          # size of each TCP transfer
HERE=$(cd "$(dirname "$0")" && pwd)
CACHE=${CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/rkspike3}
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

incus list >/dev/null 2>&1 || { echo "incus is not usable here; try: sg incus-admin -c $0" >&2; exit 2; }

clean() { for i in rkspike3-c1 rkspike3-c2 rkspike3-v1; do incus delete -f "$i" 2>/dev/null || true; done; }
case ${1:-} in
  clean) clean; exit 0 ;;
  purge) clean; incus image delete $IMAGE 2>/dev/null || true; incus image delete $VMIMAGE 2>/dev/null || true
         incus profile delete $PROFILE 2>/dev/null || true; incus network delete $BR 2>/dev/null || true; exit 0 ;;
esac

pass=0 fail=0
check() { # NAME COMMAND...
  local name=$1; shift
  if out=$("$@" 2>&1); then pass=$((pass + 1)); printf 'PASS  %s\n' "$name"; grep -E '^TCP|^rtt' <<<"$out" | sed 's/^/      /' || true; else fail=$((fail + 1)); printf 'FAIL  %s\n%s\n' "$name" "$out" | head -20; fi
}

# ---- Nebula, the official release, checked against its SHASUM256.txt ---------
mkdir -p "$CACHE/$NEBULA_VERSION"
D=$CACHE/$NEBULA_VERSION
if [ ! -x "$D/nebula" ]; then
  base=https://github.com/slackhq/nebula/releases/download/$NEBULA_VERSION
  curl -fsSL -o "$D/nebula-linux-amd64.tar.gz" "$base/nebula-linux-amd64.tar.gz"
  curl -fsSL -o "$D/SHASUM256.txt" "$base/SHASUM256.txt"
  want=$(awk '$2 == "nebula-linux-amd64.tar.gz" {print $1}' "$D/SHASUM256.txt" | head -n 1)
  have=$(sha256sum "$D/nebula-linux-amd64.tar.gz" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$have" ] || { echo "checksum mismatch for nebula $NEBULA_VERSION" >&2; exit 1; }
  tar -xzf "$D/nebula-linux-amd64.tar.gz" -C "$D" nebula nebula-cert
fi
echo "nebula $("$D/nebula" -version | awk '{print $2}'), sha256 checked"

# ---- Bridge and profile (created only when missing; the default profile is not touched)
incus network show $BR >/dev/null 2>&1 || incus network create $BR ipv4.address=10.77.0.1/24 ipv4.nat=true ipv6.address=none
if ! incus profile show $PROFILE >/dev/null 2>&1; then
  incus profile create $PROFILE
  incus profile device add $PROFILE root disk path=/ pool="$POOL"
  incus profile device add $PROFILE eth0 nic network=$BR name=eth0
  incus profile device add $PROFILE tun unix-char source=/dev/net/tun path=/dev/net/tun
fi

# Local copies, so a launch never waits on the remote's index.
incus image show $IMAGE >/dev/null 2>&1 || incus image copy "$REMOTE_IMAGE" local: --alias $IMAGE -q
incus image show $VMIMAGE >/dev/null 2>&1 || incus image copy "$REMOTE_IMAGE" local: --vm --alias $VMIMAGE -q

# `incus launch` (client 7.5.1) sometimes never returned here although the instance was created
# and running and no operation was left. The wrapper gives the client 60 s, then goes by the
# instance's state, and says when that happened.
launch() { # NAME ARGS...
  local name=$1; shift
  if ! timeout 60 incus launch "$@" "$name" -q; then
    [ "$(incus list "^$name\$" -c s -f csv)" = RUNNING ] || { echo "launch of $name failed" >&2; exit 1; }
    echo "note: incus launch $name did not return; the instance is running"
  fi
}

# ---- Instances ----------------------------------------------------------------
clean
t0=$(date +%s.%N)
launch rkspike3-c1 "$IMAGE" -p $PROFILE
launch rkspike3-c2 "$IMAGE" -p $PROFILE
t1=$(date +%s.%N)
launch rkspike3-v1 "$VMIMAGE" --vm -p $PROFILE -c limits.cpu=2 -c limits.memory=2GiB
for _ in $(seq 1 90); do incus exec rkspike3-v1 -- true 2>/dev/null && break; sleep 2; done
t2=$(date +%s.%N)
awk -v a="$t0" -v b="$t1" -v c="$t2" 'BEGIN {printf "launch: two containers %.1f s, VM to a working agent %.1f s\n", b - a, c - b}'

declare -A UNDER=([rkspike3-c1]=10.77.0.11 [rkspike3-c2]=10.77.0.12 [rkspike3-v1]=10.77.0.13)
declare -A OVER=([rkspike3-c1]=10.42.0.1 [rkspike3-c2]=10.42.0.2 [rkspike3-v1]=10.42.0.3)

for i in rkspike3-c1 rkspike3-c2 rkspike3-v1; do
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
done

# ---- Certificates and configs ---------------------------------------------------
( cd "$WORK"
  "$D/nebula-cert" ca -name rkspike3 -duration 2h >/dev/null
  for i in rkspike3-c1 rkspike3-c2 rkspike3-v1; do
    "$D/nebula-cert" sign -name "$i" -networks "${OVER[$i]}/16" -groups host -out-crt "$i.crt" -out-key "$i.key" >/dev/null
  done )
# nebula-cert sets notBefore to the second it signs. A fresh VM's clock comes from its RTC,
# which has one-second resolution, and ran up to a second behind the host here; Nebula then
# refuses the certificate as "expired" (it means not yet valid). Wait two seconds.
sleep 2
for i in rkspike3-c1 rkspike3-c2 rkspike3-v1; do
  if [ "$i" = rkspike3-c1 ]; then lh="am_lighthouse: true"; hosts="hosts: []"; smap=""
  else lh="am_lighthouse: false"; hosts="hosts: [10.42.0.1]"; smap="static_host_map: {\"10.42.0.1\": [\"10.77.0.11:4242\"]}"; fi
  cat > "$WORK/$i.yml" <<EOF
pki: {ca: /etc/nebula/ca.crt, cert: /etc/nebula/host.crt, key: /etc/nebula/host.key}
$smap
lighthouse: {$lh, interval: 10, $hosts}
listen: {host: 0.0.0.0, port: 4242}
punchy: {punch: true}
tun: {dev: nebula1, mtu: $MTU}
logging: {level: info}
firewall:
  outbound: [{port: any, proto: any, host: any}]
  inbound: [{port: any, proto: any, host: any}]
EOF
  incus exec "$i" -- mkdir -p /etc/nebula
  incus file push --mode 0755 "$D/nebula" "$i/usr/local/bin/nebula"
  incus file push "$WORK/ca.crt" "$i/etc/nebula/ca.crt"
  incus file push "$WORK/$i.crt" "$i/etc/nebula/host.crt"
  incus file push --mode 0600 "$WORK/$i.key" "$i/etc/nebula/host.key"
  incus file push "$WORK/$i.yml" "$i/etc/nebula/config.yml"
  incus exec "$i" -- systemd-run --unit nebula --collect /usr/local/bin/nebula -config /etc/nebula/config.yml >/dev/null
done

# ---- Checks -----------------------------------------------------------------------
for i in rkspike3-c1 rkspike3-c2; do
  check "$i is unprivileged (uid 0 maps to a host uid other than 0)" \
    incus exec "$i" -- sh -c 'awk "\$1==0 && \$2!=0 {ok=1} END {exit !ok}" /proc/self/uid_map'
done
for i in rkspike3-c1 rkspike3-c2 rkspike3-v1; do
  check "$i: nebula1 is up with mtu $MTU" \
    incus exec "$i" -- sh -c "for n in \$(seq 1 30); do ip link show nebula1 2>/dev/null | grep -q 'mtu $MTU' && exit 0; sleep 0.5; done; journalctl -u nebula --no-pager | tail; exit 1"
done
sleep 2
check "container -> container ping over the overlay" incus exec rkspike3-c2 -- ping -c3 -W2 10.42.0.1
check "container -> VM ping over the overlay (punched through the lighthouse)" incus exec rkspike3-c2 -- ping -c3 -W2 10.42.0.3
check "VM -> container ping over the overlay" incus exec rkspike3-v1 -- ping -c3 -W2 10.42.0.2
check "a $MTU-byte packet passes unfragmented (ping -M do -s $((MTU - 28)))" incus exec rkspike3-c2 -- ping -c2 -W2 -M do -s $((MTU - 28)) 10.42.0.3
check "a $((MTU + 1))-byte packet is refused locally (DF)" sh -c "! incus exec rkspike3-c2 -- ping -c1 -W2 -M do -s $((MTU - 27)) 10.42.0.3"
echo "latency over the overlay, c2 -> v1:"; incus exec rkspike3-c2 -- ping -c20 -i0.2 -q 10.42.0.3 | tail -1
echo "latency on the bridge,   c2 -> v1:"; incus exec rkspike3-c2 -- ping -c20 -i0.2 -q 10.77.0.13 | tail -1

transfer() { # FROM TO_ADDRESS TO_INSTANCE LABEL
  # The receiver counts what arrives, so a transfer that did not happen cannot pass.
  incus exec "$3" -- sh -c 'systemctl stop rkrx 2>/dev/null; rm -f /tmp/rx; systemd-run -q --unit rkrx --collect sh -c "nc -l 9000 | wc -c > /tmp/rx.part && mv /tmp/rx.part /tmp/rx"; sleep 0.5'
  local s e got
  s=$(date +%s.%N)
  incus exec "$1" -- sh -c "head -c ${MB}M /dev/zero | nc -N $2 9000"
  got=$(incus exec "$3" -- sh -c 'for n in $(seq 1 100); do [ -s /tmp/rx ] && cat /tmp/rx && exit 0; sleep 0.1; done; exit 1')
  e=$(date +%s.%N)
  [ "$got" = $((MB * 1024 * 1024)) ] || { echo "received $got bytes, sent $((MB * 1024 * 1024))"; return 1; }
  awk -v l="$4" -v mb="$MB" -v s="$s" -v e="$e" 'BEGIN {printf "TCP %s: %d MiB in %.2f s = %.0f Mbit/s\n", l, mb, e - s, mb * 8.388608 / (e - s)}'
}
check "TCP transfer container -> container over the overlay" transfer rkspike3-c2 10.42.0.1 rkspike3-c1 "c2 -> c1 overlay"
check "TCP transfer container -> VM over the overlay" transfer rkspike3-c2 10.42.0.3 rkspike3-v1 "c2 -> v1 overlay"
check "TCP transfer container -> VM on the bridge (baseline)" transfer rkspike3-c2 10.77.0.13 rkspike3-v1 "c2 -> v1 bridge"

echo "host kernel $(uname -r), incus $(incus version | awk '/Server/ {print $3}'), VM kernel $(incus exec rkspike3-v1 -- uname -r)"
echo "$pass passed, $fail failed"
[ "${KEEP:-0}" = 1 ] || clean
[ "$fail" = 0 ]
