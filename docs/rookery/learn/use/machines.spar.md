# Machines and provisioners {#machines}

*Provisioners* make *machines*, containers and virtual machines that can join Rookery as hosts. Incus and Docker are built into Rookery.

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

In **Machines**, choose **Create machine**. Enter a name, pick a provisioner and choose a **Profile**. Creating a machine from a space also links it to that space.

| Profile | What you get |
| --- | --- |
| **None** (the form default) | A standalone machine. It stays outside the host inventory. |
| **Managed** | A host with the Rookery agent. |
| **Nest** | A host that can offer provisioners. Select an engine under **Features**. |
| **Workstation** | A host for development. Select **Theia IDE** for a workspace or **Shared desktop** for [desktop access](#learn.use.remote_desktop). |

For a nest or workstation, choose the features to apply and expand **Role settings** to override defaults such as the time zone. The choices depend on the installed plugins. The host name defaults to the machine name. Leave **Machine resources** blank to use the provisioner's defaults.

The CLI defaults to a managed host. Use `--no-host` for the equivalent of **None**.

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

A space holds machines by link, so a project carries them. `Spaces.link` of `rookery.spaces` takes the space and the machine's address, `machine://<id>`, and needs manage on the space. `Machines.list` with a `space` lists the machines linked to it, and each record has the `spaces` it is in. Destroying a machine drops its links.

## Provisioners of your own {#provisioners_of_your_own}

A provisioner is any facet of the interface `rookery.provisioner@1` that a host's node publishes as `host.<id>.prov.<plugin>.<type>`. It adds a method `createMachine` whose input holds the machine's token, name and labels and an `arguments` struct of its own; the struct's fields, with their `sparrow.title` and `sparrow.doc` descriptions and `rookery.ui.default` defaults, are what `machine create` asks for. A provisioner can do what its facet has methods for. Its engine's connection is the nest's business: Rookery keeps no settings or secrets for it. The nest's grants decide who may use it.

## Machines Rookery can't make {#machines_rookery_cant_make}

For a cloud's VM or any machine an engine doesn't make, a cloud-init seed joins it. See [Cloud machine from a seed](#learn.deploy.cloud).
