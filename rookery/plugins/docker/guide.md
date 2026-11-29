# Docker

This plugin installs the Docker engine on a node and offers the provisioner
type `docker/container` there. The provisioner is written into Rookery in Go:
the node's rookeryd talks to Docker over its local socket, with no SSH.

## The feature `docker/engine`

    rookery profile set NODE --type node --feature docker/engine
    rookery apply NODE

| Part | Set-up |
| --- | --- |
| Docker | `docker.io` with Compose and Buildx, from Ubuntu's packages |
| The agent account | Joins the group `docker` unless it is root |
| Sysbox | With `--feature docker/engine:sysbox=true`, Sysbox beside Docker, checked against its SHA-256 |

An engine that is installed already, from Ubuntu's packages or Docker's own,
is taken as it is, with its containers, volumes and settings.

## Machines

After the apply Rookery registers the node's offer as
`NODE-docker-container`. A machine is a privileged container with systemd,
started from the machine image, that joins the mesh as a host:

    rookery machine create build1 --provisioner NODE-docker-container --type managed

| Argument | Default | Meaning |
| --- | --- | --- |
| `image` | `rookery-machine` | The machine image, which runs systemd. `make machine-images` builds it |
| `cpus` | none | How many CPUs it may use, such as 2 |
| `memory` | none | How much memory it may use, such as 4GiB |
| `network` | the default bridge | The Docker network it is on |

Root in such a container is root on the Docker host, so give
`docker/container` machines only to people you would give the node.

`rookery machine start|stop|exec|logs|delete NAME` act on the machine through
the node. Deleting a machine removes its host.
