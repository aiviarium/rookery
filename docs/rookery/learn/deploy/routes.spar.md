# Deploying hosts {#routes}

Every route puts the `rookery` program and a one-time invite on the machine, and runs `rookery host join` there. Only how they get there differs.

| Machine | Route | Page |
| --- | --- | --- |
| One you can reach over SSH | `rookery host add` | [Existing machine over SSH](#learn.deploy.ssh) |
| A container or VM on one of your nests | `rookery machine create` | [Machines and provisioners](#learn.use.machines) |
| A cloud VM, or any machine that takes cloud-init | `rookery host invite --cloud-init` or `rookery machine seed` | [Cloud machine from a seed](#learn.deploy.cloud) |
| Any machine, from its own shell | The line `rookery host invite` prints | [Hosts](#learn.use.hosts.enrolling.from_the_hosts_shell) |
| A laptop or a blank machine | Ubuntu or Debian from its own installer, then the line above | [Hosts](#learn.use.hosts.enrolling.a_blank_machine) |

The machine needs outbound access to the server's edge, over UDP for QUIC or TCP port 443, and nothing reachable from outside.
