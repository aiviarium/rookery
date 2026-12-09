# Services {#services}

A *service* is one container image that Rookery runs on a host as a Compose project. Any host can run services once the feature `docker/engine` is applied, whatever its type. A service has an id that never changes and a name you can change.

```bash
rookery profile set studio --feature docker/engine --keep
rookery apply studio
```

## Make and deploy a service {#make_and_deploy_a_service}

```bash
rookery service create web --host studio --image nginx:1.27 \
  --port 8080:80 --mount web-data:/usr/share/nginx/html --secret API_TOKEN=web-token
printf %s "$TOKEN" | rookery service secret web-token
rookery service deploy web
rookery service show web
```

Each saved spec is a revision. `service edit` saves a new one, in `EDITOR` or from `--file` and flags. A deploy deploys a revision, the latest by default, as a job. `service rollback` deploys the revision before the deployed one, or `--revision N`.

| Command | What it does |
| --- | --- |
| `rookery service list` | The services, with their state and revisions |
| `rookery service revisions web` | Every revision, newest first |
| `rookery service start\|stop\|restart web` | Act on the containers |
| `rookery service logs web --follow` | The container logs |
| `rookery service remove web` | Take it down and forget it |

## The spec {#the_spec}

`--file` takes the spec as YAML or JSON, the form `rookery service show web --json` prints.

| Field | What it is |
| --- | --- |
| `image` | The image, such as `nginx:1.27` |
| `digest` | Pins the image: `sha256:` and 64 hex digits |
| `command`, `entrypoint` | Replace the image's |
| `env` | Variables. Each value is `literal: TEXT` or `secret: {name: NAME}` |
| `ports` | `container` and `host` ports, `protocol` (`tcp` or `udp`) and `bind`. `host` is the container's port by default |
| `mounts` | `kind` is `named`, `bind` or `tmpfs`. `target` is the path in the container. A named mount sets `volume`, a bind mount `source` and a tmpfs `sizeBytes`. `readOnly` |
| `files` | `path` in the container, `content`, `mode` (0644 by default). Mounted read-only |
| `restart` | `no`, `onFailure`, `unlessStopped` (the default) or `always` |
| `health` | `command`, `intervalMs`, `timeoutMs`, `retries`, `startPeriodMs`. One command item runs in a shell |
| `cpus`, `memoryBytes` | Limits |
| `user`, `workdir` | Who the process runs as, and where it starts |
| `compose` | Compose YAML that replaces the file Rookery renders. Secrets are still given as `${NAME}` |

```yaml
image: postgres:17
env:
  - name: POSTGRES_PASSWORD
    value: {secret: {name: db-password}}
ports:
  - {container: 5432, bind: local}
mounts:
  - {kind: named, target: /var/lib/postgresql/data, volume: db-data}
health:
  command: ["pg_isready -U postgres"]
  intervalMs: 10000
memoryBytes: 1073741824
```

| Bind | Address on the host | Reached from |
| --- | --- | --- |
| `local` (default) | 127.0.0.1 | The host itself |
| `public` | 0.0.0.0 | Every network. Docker's rules bypass the host's firewall |

A spec from an earlier release that binds a port to `mesh` is bound to loopback instead.

## Secrets {#secrets}

A secret's value never goes in the spec, the Compose file, a log or a command line. Secrets are global secrets of `rookery.secrets` in the namespace `rookery.services`, set by an admin with `rookery service secret NAME`. A deploy reads them, and the host writes them to `secrets.env` with mode 0600 and gives them to `docker compose` in its environment.

## Volumes {#volumes}

Named mounts use volumes of the host's engine, which Rookery manages and labels `rookery.volume=NAME`. A deploy makes the volumes its spec uses that the host lacks.

```bash
rookery volume create db-data --host studio --owner 999:999
rookery volume list --host studio --sizes
rookery volume prune --host studio --dry-run
```

| Setting | Meaning |
| --- | --- |
| `--owner UID:GID` | Gives the volume's root folder to that owner once it is made |
| `--no-keep` | Removes it with the last service that mounts it |

`volume remove` is refused while a container or a deployed service mounts the volume. `service remove` keeps volumes by default: `--delete-volumes` removes those no other service mounts, and `--keep-volumes` keeps every one.

## On the host {#on_the_host}

A service is the Compose project `rookery-ID`, kept in `/var/lib/rookery/services/ID/` (mode 0700). Its containers have the label `rookery.service=ID`. A shell in a container is a terminal session on the host that runs `docker exec`. The console opens one. From the CLI, open a terminal with `rookery session open studio --terminal`, attach to it and run `docker exec -it CONTAINER sh`.
