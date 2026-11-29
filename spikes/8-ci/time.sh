#!/usr/bin/env bash
# Spike 8, the local half: build the pre-built image once and time, per engine,
# how long a new machine takes from that image to an applied host.
#
#   ./time.sh              Docker, and Incus too when `incus` works in this shell
#   ENGINES=docker ./time.sh
#   N=10 ./time.sh         machines per engine (default 5)
#   ./time.sh clean        remove what it made (containers, instances, images)
#
# Steps timed per machine: clone and start (docker run, or incus launch from the
# image), "host join" (the stub binary), and `ansible-playbook -c local` with a
# trivial playbook. Needs docker, go, and for Incus the profile rkspike
# (spikes/3-incus-tun/run.sh makes it). Docker names start with rk8-, Incus
# names with rkspike8-.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
N=${N:-5}
IMG=rk8-image
IIMG=rkspike8-image
if [ -z "${ENGINES:-}" ]; then
  ENGINES=docker
  incus list >/dev/null 2>&1 && ENGINES="docker incus"
fi
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

clean() {
  docker ps -aq --filter name=rk8- | xargs -r docker rm -f >/dev/null
  docker image rm -f $IMG >/dev/null 2>&1 || true
  if incus list >/dev/null 2>&1; then
    for i in $(incus list rkspike8- -c n -f csv); do incus delete -f "$i"; done
    incus image delete $IIMG 2>/dev/null || true
  fi
}
[ "${1:-}" = clean ] && { clean; exit 0; }

now() { date +%s.%N; }
dt() { awk -v a="$1" -v b="$2" 'BEGIN {printf "%.2f", b - a}'; }
stats() { # LABEL VALUES...: min, median, max
  local label=$1; shift
  printf '%s\n' "$@" | sort -n | awk -v l="$label" '{v[NR]=$1} END {printf "  %-34s min %6.2f  median %6.2f  max %6.2f s\n", l, v[1], v[int((NR+1)/2)], v[NR]}'
}

# ---- The image ------------------------------------------------------------
cp "$HERE/Dockerfile" "$HERE/playbook.yml" "$WORK/"
(cd "$HERE/stub" && CGO_ENABLED=0 go build -trimpath -ldflags=-s -o "$WORK/rookery" .)
t=$(now)
docker build -q -t $IMG "$WORK" >/dev/null
echo "docker build: $(dt "$t" "$(now)") s (cached layers count; 'docker builder prune' for a cold build)"
echo "image size: $(docker image inspect $IMG --format '{{.Size}}' | awk '{printf "%.0f MB", $1/1e6}')"

PLAY="ansible-playbook -c local -i localhost, /usr/local/share/rookery/playbook.yml"

if [[ " $ENGINES " == *" docker "* ]]; then
  echo "Docker, $N machines:"
  S=() J=() A=() T=()
  for i in $(seq 1 "$N"); do
    docker rm -f rk8-h$i >/dev/null 2>&1 || true
    t0=$(now)
    docker run -d --name rk8-h$i $IMG >/dev/null
    docker exec rk8-h$i true
    t1=$(now)
    docker exec rk8-h$i rookery host join stub-invite >/dev/null
    t2=$(now)
    docker exec rk8-h$i $PLAY >/dev/null
    t3=$(now)
    docker exec rk8-h$i test -s /var/lib/rookery-applied
    S+=("$(dt "$t0" "$t1")") J+=("$(dt "$t1" "$t2")") A+=("$(dt "$t2" "$t3")") T+=("$(dt "$t0" "$t3")")
  done
  stats "clone and start (run to exec)" "${S[@]}"
  stats "host join (stub)" "${J[@]}"
  stats "ansible-playbook -c local" "${A[@]}"
  stats "image to applied host" "${T[@]}"
  docker ps -aq --filter name=rk8-h | xargs -r docker rm -f >/dev/null
fi

if [[ " $ENGINES " == *" incus "* ]]; then
  # The Incus image is the Docker image's root file system with Incus metadata.
  t=$(now)
  cid=$(docker create $IMG)
  docker export "$cid" | gzip -1 > "$WORK/rootfs.tar.gz"
  docker rm "$cid" >/dev/null
  cat > "$WORK/metadata.yaml" <<EOF
architecture: x86_64
creation_date: $(date +%s)
properties: {description: "rkspike8 pre-built image (Ubuntu 24.04, Ansible, rookery stub)", os: ubuntu, release: noble}
EOF
  tar -czf "$WORK/meta.tar.gz" -C "$WORK" metadata.yaml
  incus image delete $IIMG 2>/dev/null || true
  incus image import "$WORK/meta.tar.gz" "$WORK/rootfs.tar.gz" --alias $IIMG >/dev/null
  echo "incus image from the docker image: $(dt "$t" "$(now)") s"
  echo "Incus containers, $N machines:"
  S=() J=() A=() T=()
  for i in $(seq 1 "$N"); do
    incus delete -f rkspike8-h$i 2>/dev/null || true
    t0=$(now)
    # incus launch 7.5.1 sometimes did not return although the instance ran (spike 3), so the
    # client runs in the background and the instance's state decides.
    timeout 120 incus launch $IIMG rkspike8-h$i -p rkspike -q >/dev/null 2>&1 &
    for _ in $(seq 1 1200); do [ "$(incus list "^rkspike8-h$i\$" -c s -f csv 2>/dev/null)" = RUNNING ] && break; sleep 0.1; done
    # Started means systemd has finished booting, as a real host would need.
    for _ in $(seq 1 200); do
      st=$(incus exec rkspike8-h$i -- systemctl is-system-running 2>/dev/null || true)
      case $st in running|degraded) break ;; esac
      sleep 0.1
    done
    t1=$(now)
    incus exec rkspike8-h$i -- rookery host join stub-invite >/dev/null
    t2=$(now)
    incus exec rkspike8-h$i -- $PLAY >/dev/null
    t3=$(now)
    incus exec rkspike8-h$i -- test -s /var/lib/rookery-applied
    S+=("$(dt "$t0" "$t1")") J+=("$(dt "$t1" "$t2")") A+=("$(dt "$t2" "$t3")") T+=("$(dt "$t0" "$t3")")
  done
  stats "clone and start (launch to systemd up)" "${S[@]}"
  stats "host join (stub)" "${J[@]}"
  stats "ansible-playbook -c local" "${A[@]}"
  stats "image to applied host" "${T[@]}"
  for i in $(seq 1 "$N"); do incus delete -f rkspike8-h$i; done
fi
[ "${KEEP:-0}" = 1 ] || clean
