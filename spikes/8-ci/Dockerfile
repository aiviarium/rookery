# The pre-built machine image of plan section 8: Ubuntu, Ansible, Nebula's
# dependencies and the rookery binary (a stub here). The same root file system
# becomes the Incus image (image.sh), so there is one recipe for both engines.
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ansible-core python3-apt systemd systemd-sysv dbus iproute2 iputils-ping \
      netcat-openbsd ca-certificates netplan.io \
 && apt-get clean && rm -rf /var/lib/apt/lists/*
COPY rookery /usr/local/bin/rookery
COPY playbook.yml /usr/local/share/rookery/playbook.yml
CMD ["sleep", "infinity"]
