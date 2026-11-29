# The machine image (plan section 8): Ubuntu 24.04 with systemd, what
# Nebula needs, ansible-core and the role's base packages, so a new
# machine is a clone, a `rookery host join` and an apply that checks more
# than it installs. One recipe for both engines: the Docker image is
# built from it, and the Incus container image is its root file system
# (make machine-images). The rookery binary is not in it: the node pushes
# its own when the machine joins, so the image never holds a stale one.
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8 container=docker
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus iproute2 iputils-ping netplan.io procps kmod \
      ansible-core python3-apt python3 \
      sudo ca-certificates curl gnupg locales tzdata git jq rsync unzip xz-utils zstd unattended-upgrades \
 && apt-get clean && rm -rf /var/lib/apt/lists/* \
 && systemctl mask systemd-udevd.service systemd-udev-trigger.service getty.target console-getty.service \
      systemd-modules-load.service systemd-networkd-wait-online.service \
 && rm -f /etc/machine-id /var/lib/dbus/machine-id && touch /etc/machine-id \
 && useradd -m -s /bin/bash agent \
 && systemctl enable systemd-networkd.service
# Incus gives a container eth0 and no address; Docker sets eth0 up itself,
# so the match leaves it alone there.
COPY 10-rookery-eth0.network /etc/systemd/network/
# systemd stops cleanly on this signal, not on SIGTERM.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
