# The machine image (spec: rookery.machines): Ubuntu 24.04 with systemd,
# ansible-core and the role's base packages, so a new machine is a clone, a
# `rookery host join` and an apply that checks more than it installs. One
# recipe for both engines: the Docker image is built from it, and the Incus
# container image is its root file system (make machine-images). The
# rookery binary is not in it: the node pushes its own when the machine
# joins, so the image never holds a stale one.
#
# The target apply is the same machine with what an apply installs
# already there (Docker, Incus and the workstation's build tools), for the
# e2e's hosts and the apply contract: their applies then check more than
# they install. build.sh makes it as $NAME-apply.
FROM ubuntu:24.04 AS machine
LABEL org.opencontainers.image.source="https://github.com/aiviarium/rookery" \
      org.opencontainers.image.licenses="MIT OR Apache-2.0"
ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8 container=docker
# systemd-resolved is only a recommends of systemd. It takes the name servers
# DHCP hands out (an Incus container gets them from its bridge) and serves
# them at the stub that resolv.conf links to; build.sh makes that link in the
# Incus image, and Docker mounts its own resolv.conf.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      systemd systemd-sysv systemd-resolved dbus iproute2 iputils-ping netplan.io procps kmod \
      ansible-core python3-apt python3 \
      sudo ca-certificates curl gnupg locales tzdata git jq rsync unzip xz-utils zstd unattended-upgrades \
 && apt-get clean && rm -rf /var/lib/apt/lists/* \
 && systemctl mask systemd-udevd.service systemd-udev-trigger.service getty.target console-getty.service \
      systemd-modules-load.service systemd-networkd-wait-online.service \
 && systemctl set-default multi-user.target \
 && systemctl mask display-manager.service lightdm.service gdm.service gdm3.service sddm.service \
 && rm -f /etc/machine-id /var/lib/dbus/machine-id && touch /etc/machine-id \
 && useradd -m -s /bin/bash agent \
 && systemctl enable systemd-networkd.service
# Incus gives a container eth0 and no address; Docker sets eth0 up itself,
# so the match leaves it alone there.
COPY 10-rookery-eth0.network /etc/systemd/network/
# systemd stops cleanly on this signal, not on SIGTERM.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

# Everything the e2e's applies install, gh for the workstation's github/cli
# too, and the workstation desktop's packages (the desktop list in
# rookery/plugins/workstation/plugin.spar), which are hundreds of megabytes
# and slow to unpack: the apply contract then checks them, not downloads
# them. They come with their recommends, as the role installs them.
FROM machine AS apply
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      openssh-client ripgrep fd-find zip wget python3-venv python3-pip build-essential pkg-config gh \
      docker.io docker-buildx docker-compose-v2 incus \
 && apt-get clean && rm -rf /var/lib/apt/lists/* \
 && systemctl disable docker.service docker.socket \
 && apt-get update \
 && apt-get install -y \
      dbus-user-session dbus-x11 xfce4 xfce4-terminal tigervnc-standalone-server tigervnc-tools \
      novnc websockify xauth x11-utils x11-xserver-utils xdotool wmctrl xclip scrot \
      xdg-utils xdg-user-dirs xdg-desktop-portal-gtk gnome-keyring libsecret-tools \
      libgl1-mesa-dri libgl1 libglu1-mesa libegl1 libgbm1 libvulkan1 mesa-vulkan-drivers \
      mesa-utils vulkan-tools xvfb imagemagick fonts-dejavu \
 && apt-get clean && rm -rf /var/lib/apt/lists/*
