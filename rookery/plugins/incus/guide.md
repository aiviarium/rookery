# Incus

This plugin installs Incus on a node and offers two provisioner types there:

| Type | What it makes |
| --- | --- |
| `incus/container` | A system container. It starts fast and shares the node's kernel. |
| `incus/vm` | A virtual machine. The node needs KVM. |

Both are written into Rookery in Go. The node's rookeryd talks to Incus over
its local socket, so no Incus API listens on the network and no SSH is used.

## The feature `incus/server`

Add the feature to a node's profile and apply it:

    rookery profile set NODE --type node --feature incus/server
    rookery apply NODE

| Part | Set-up |
| --- | --- |
| Incus | From Ubuntu's packages, with QEMU for virtual machines |
| Network | The bridge `incusbr0` at `10.77.0.1/24`. The node routes the guests' traffic out. No IPv6 |
| Storage | A pool named `default` with the driver `dir`, in a folder on the node's root file system |
| Default profile | Nesting is on. A container's systemd needs it, and so does Docker in a guest |
| In a container | The node's own id range for guests is fitted into the container's, so guests start |
| Docker beside it | A unit lets the guests' bridge through Docker's firewall |

An Incus that was set up before keeps its pools, networks, profiles and trust.
The feature makes a storage pool only in a folder or a file system that is
already there, since a pool made on a disk would erase it.

The feature's arguments:

| Argument | Default | Meaning |
| --- | --- | --- |
| `virtual_machines` | `true` | Install QEMU and offer `incus/vm` |
| `pool` | `default` | The storage pool's name |
| `pool_driver` | `dir` | `dir`, `btrfs`, `zfs` or `lvm` |
| `pool_source` | empty | An existing folder, btrfs file system, ZFS pool or LVM volume group. Never a disk |
| `bridge` | `incusbr0` | The guests' bridge |
| `bridge_address` | `10.77.0.1/24` | The node's address on the bridge. It must not be a network the node is on already |

Set one with `--feature incus/server:pool_driver=btrfs,pool_source=/srv/incus`.

## Provisioners and machines

After the apply, the node publishes a provisioner facet for each type,
`host.ID.prov.incus.container` and `host.ID.prov.incus.vm`, and
`rookery provisioner list` shows them. Give `--provisioner` the facet, or the
type when one node offers it. Make a machine that joins as a host and is
applied with its profile:

    rookery machine create box1 --provisioner incus/container --type workstation
    rookery machine create vm1 --provisioner incus/vm cpus=4 memory=8GiB

| Argument | Default | Meaning |
| --- | --- | --- |
| `image` | `images:ubuntu/24.04` (`/cloud` for a VM) | A local alias such as `rookery-machine`, or `images:ALIAS` |
| `cpus` | none (2 for a VM) | How many CPUs it may use |
| `memory` | none (4GiB for a VM) | How much memory it may use |
| `disk` | the profile's | The size of its root disk |
| `pool` | the profile's | The storage pool of its root disk |
| `network` | the profile's | The network it is attached to |
| `nesting` | `true` | Whether containers can run in it (for containers) |
| `network_config` | DHCP | cloud-init's network configuration (for VMs) |

Rookery gives each machine the profile `rookery-nebula`, which adds `/dev/net/tun` so
the machine runs Nebula with an identity of its own. The node's rookeryd pushes
its own `rookery` binary and a one-time invite into the machine through Incus's
file API, and runs `rookery host join` there.

`rookery machine start|stop|exec|logs|delete NAME` act on the machine through
the node. Deleting a machine removes its host.

## Virtual machines from another Incus

A node in a container cannot boot VMs. Set `ROOKERY_INCUS_VM_SOCKET` in the
rookeryd unit's environment to an Incus socket that can (a socket proxied in
from the machine it runs on, say), and the node's `incus/vm` provisioner
makes its VMs there.
