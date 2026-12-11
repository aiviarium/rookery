# Docker

This plugin installs the Docker engine on a host, which can then run
Rookery's services (`rookery service`). On a nest it also offers the
provisioner type `docker/container`. The provisioner is written into Rookery
in Go: the nest's rookeryd talks to Docker over its local socket, with no
SSH.

## The feature `docker/engine`

    rookery profile set HOST --feature docker/engine
    rookery apply HOST

| Part | Set-up |
| --- | --- |
| Docker | `docker.io` with Compose and Buildx, from Ubuntu's packages |
| The agent account | Joins the group `docker` unless it is root |
| Sysbox | With `--feature docker/engine:sysbox=true`, Sysbox beside Docker, checked against its SHA-256 |

An engine that is installed already, from Ubuntu's packages or Docker's own,
is taken as it is, with its containers, volumes and settings. Services need
its Compose plugin: `docker compose version` has to work.

## Services

A service is a Compose project in `/var/lib/rookery/services/ID` on the host,
run as `rookery-ID`. Its containers have the label `rookery.service=ID`, and
the volumes Rookery makes have `rookery.volume=NAME`.

## Machines

After the apply Rookery registers the nest's offer as
`NEST-docker-container`. A machine is a container with systemd,
started from the machine image, that joins Rookery as a host:

    rookery machine create build1 --provisioner NEST-docker-container --type managed

| Argument | Default | Meaning |
| --- | --- | --- |
| `image` | `rookery-machine` | The machine image, which runs systemd. The nest pulls the one published with its release the first time it is used, or builds it from Rookery's recipe when it can't |
| `cpus` | none | How many CPUs it may use, such as 2 |
| `memory` | none | How much memory it may use, such as 4GiB |
| `network` | the default bridge | The Docker network it is on |

The feature's config gives new machines their defaults:

| Field | Default | Meaning |
| --- | --- | --- |
| `network` | `rookery` | The bridge network it joins. The apply makes one with that name if it is missing. |
| `cpus` | 0 | How many CPUs it may use. 0 means as many as the engine allows. |
| `memory` | empty | How much memory it may use. Empty means as much as the engine allows. |

A machine's own argument overrides them.

Use trusted workloads only. The default runtime needs cgroup v2,
SYS_ADMIN and NET_ADMIN for systemd and nested Docker. It relaxes the
seccomp and AppArmor profiles and uses the SELinux container runtime
type. Docker still restricts devices. Sysbox handles nesting itself.

For older privileged machines, disable automatic restarts on the nest,
stop the machines, back up their data and recreate them. Updating the
provisioner alone cannot change Docker's stored restart policy.

`rookery machine start|stop|exec|logs|delete NAME` act on the machine through
the nest. Deleting a machine removes its host.
