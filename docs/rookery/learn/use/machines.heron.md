# Machines and provisioners {#machines}

*Provisioners* make *machines*, containers and virtual machines that join Rookery as hosts and are applied with their profiles. Incus and Docker are built into Rookery.

| Provisioner type | Makes | Offered by the feature |
| --- | --- | --- |
| `incus/container` | An Incus system container | `incus/server` |
| `incus/vm` | An Incus KVM guest. The nest needs KVM | `incus/server` |
| `docker/container` | A Docker container that runs systemd | `docker/engine` |

## Set up a nest {#set_up_a_nest}

A nest is a `nest` host with an engine's feature:

```bash
rookery host add big root@203.0.113.20 --type nest --feature incus/server --feature docker/engine
rookery apply big
```

After the apply, the nest publishes a facet `host.<id>.prov.<plugin>.<type>` for each provisioner its features offer. Rookery stores nothing about them; `provisioner list` lists the facets at the hub, with how many machines each holds:

```bash
rookery provisioner list      # incus/container, incus/vm, docker/container on big
rookery provisioner check incus/container
```

On one machine, the server can be its own nest: `rookery server install --nest` (see [the server](#learn.use.server.the_server_as_a_nest)).

`--provisioner` and `provisioner check` take the facet, or the type when only one nest offers it. A nest's rookeryd talks to the engine on its local socket. An apply that would drop a provisioner that machines still use is refused.

## Make a machine {#make_a_machine}

```bash
rookery machine create web-1 --provisioner incus/container
rookery machine create ci-1 --provisioner incus/vm --type nest --feature docker/engine memory=8GiB disk=40GiB
rookery machine create tmp-1 --provisioner host.<id>.prov.docker.container image=rookery-machine:latest
```

Creating a machine is a job, which `machine create` follows. The engine makes the machine. Then the nest's rookeryd puts its own `rookery` program and a one-time host invite into it through the engine's exec and file API, and runs `rookery host join` there. Last, the new host is applied with its profile. No SSH is used.

| Flag | Does |
| --- | --- |
| `--type T` | The host it becomes: `managed` (the default), `nest` or `workstation` |
| `--feature F`, `--label K=V` | Its profile's features and its labels |
| `--no-host` | Make the machine only, without a host that joins |
| `--no-follow` | Print the job's id and return |

The machine's arguments follow as `NAME=VALUE`. They are the fields of the provisioner's `createMachine` input, so each value is read as its field's type and a name the provisioner doesn't take is refused:

| Argument | Incus | Docker |
| --- | --- | --- |
| `image` | `images:ubuntu/24.04`, or `images:ubuntu/24.04/cloud` for a VM, or a local alias such as `rookery-machine` | `rookery-machine:latest` |
| `cpus`, `memory` | No limit for a container. A VM gets 2 and `4GiB` | No limit |
| `disk`, `pool` | The profile's | |
| `network` | The default profile's | The default bridge |
| `nesting` | `true`, so Docker runs inside the container | |
| `network_config` | A VM's netplan, for a network without DHCP | |

In the console, **Make a machine** in Machines walks through the same in a full-window flow: the provisioner, grouped by the nest that offers it; its arguments; the name and the host type; for a nest or a workstation, its features and their settings; a review; then the job, until the host is online. A feature the console adds brings the features it needs with it.

The machine image `rookery-machine` has Ubuntu 24.04 with systemd, ansible-core and the role's base packages, so a machine is applied in seconds rather than minutes. It is built from a checkout with `make machine-images`. A plain Ubuntu image works too, only slower.

## Look after machines {#look_after_machines}

```bash
rookery machine list                 # --json for the full records
rookery machine stop web-1
rookery machine start web-1
rookery machine exec web-1 -- systemctl status rookeryd
rookery machine logs web-1 -n 100 --follow
rookery machine delete web-1
```

`machine exec` and `machine logs` go through the engine, so they work before rookeryd is up. `machine delete` destroys the machine and removes its host.

## Provisioners of your own {#provisioners_of_your_own}

A provisioner is any facet of the interface `rookery.provisioner@1` that a host's node publishes as `host.<id>.prov.<plugin>.<type>`. It adds a method `createMachine` whose input holds the machine's token, name and labels and an `arguments` struct of its own; the struct's fields, with their `rookery.ui.*` labels, help and defaults, are what `machine create` and the console ask for. A provisioner can do what its facet has methods for. Its engine's connection is the nest's business: Rookery keeps no settings or secrets for it. The nest's grants decide who may use it.

## Machines Rookery can't make {#machines_rookery_cant_make}

For a cloud's VM or any machine an engine doesn't make, a cloud-init seed joins it. See [Cloud machine from a seed](#learn.deploy.cloud).
