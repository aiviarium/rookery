# rookery.services@1 {#rookery_services_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Docker services on hosts that have docker/engine applied: structured specs with revisions, deploys and rollbacks as jobs, start, stop, status, logs and a shell in a container, and the volumes on those hosts.

- Version: 1.0.0
- Implemented by: rookery.services on node rookery
- Hash: `0114902db9de86c1764fab9e070d4d8e57c5171d1ec99e63425c9034ef724f62b8`
- Vectors: vectors/rookery.services@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Services {#rookery_services_v1_service_0_services}

Services and their revisions.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [ServiceQuery](#rookery_services_v1_servicequery) | [ServicePage](#rookery_services_v1_servicepage) | use |  | The services the caller may view, by name. (idempotent) |
| 1 | `get` | uuid | [Service](#rookery_services_v1_service) | use | not_found | One service. (idempotent) |
| 2 | `create` | [CreateService](#rookery_services_v1_createservice) | [Service](#rookery_services_v1_service) | use | invalid_argument, not_found, already_exists, permission_denied | Makes a service at revision 1, not deployed. Needs manage on rookery.services or on the host. |
| 3 | `update` | [ServiceUpdate](#rookery_services_v1_serviceupdate) | [Service](#rookery_services_v1_service) | use | invalid_argument, not_found, already_exists, permission_denied | Renames a service. Needs manage on it. |
| 4 | `put` | [PutSpec](#rookery_services_v1_putspec) | [Revision](#rookery_services_v1_revision) | use | invalid_argument, not_found, permission_denied, aborted | Saves a new revision of a service's spec. It is not deployed until deploy. Needs manage on it. |
| 5 | `revision` | [RevisionAt](#rookery_services_v1_revisionat) | [Revision](#rookery_services_v1_revision) | use | not_found | One revision. (idempotent) |
| 6 | `revisions` | [RevisionQuery](#rookery_services_v1_revisionquery) | list&lt;[Revision](#rookery_services_v1_revision)> | use | not_found | A service's revisions, newest first. (idempotent) |
| 7 | `remove` | [RemoveService](#rookery_services_v1_removeservice) | [JobRef](#rookery_services_v1_jobref) | use | not_found, permission_denied, failed_precondition | Takes a service down on its host and forgets it with its revisions, as a job. Needs manage on it. |
| 8 | `hosts` | unit | list&lt;[ServiceHost](#rookery_services_v1_servicehost)> | use |  | The hosts whose profile holds docker/engine, online or not, that the caller may make services on. (idempotent) |

## Service 1: Deploys {#rookery_services_v1_service_1_deploys}

Deploying and running services. Each is a job; one runs at a time per service.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 20 | `deploy` | [DeployRequest](#rookery_services_v1_deployrequest) | [JobRef](#rookery_services_v1_jobref) | use | invalid_argument, not_found, permission_denied, failed_precondition | Renders a revision to a Compose file, resolves its secrets and brings it up on the host, as a job. Needs manage on it, and docker/engine on the host. |
| 21 | `rollback` | [RollbackRequest](#rookery_services_v1_rollbackrequest) | [JobRef](#rookery_services_v1_jobref) | use | not_found, permission_denied, failed_precondition | Deploys an earlier revision, as a job. Needs manage on it. |
| 22 | `start` | uuid | [JobRef](#rookery_services_v1_jobref) | use | not_found, permission_denied, failed_precondition | Starts a service's containers, as a job. Needs manage on it. |
| 23 | `stop` | uuid | [JobRef](#rookery_services_v1_jobref) | use | not_found, permission_denied, failed_precondition | Stops a service's containers, as a job. Needs manage on it. |
| 24 | `restart` | uuid | [JobRef](#rookery_services_v1_jobref) | use | not_found, permission_denied, failed_precondition | Restarts a service's containers, as a job. Needs manage on it. |
| 25 | `status` | uuid | [ServiceStatus](#rookery_services_v1_servicestatus) | use | not_found | How a service is doing, read from its host now. (idempotent) |
| 26 | `logs` | [ServiceLogs](#rookery_services_v1_servicelogs) | stream&lt;[LogItem](#rookery_services_v1_logitem)> | use | not_found, permission_denied, failed_precondition | A service's container logs, then new lines with follow. Each item's fields hold its container's name under container. Needs use on it. |
| 27 | `terminal` | [TerminalRequest](#rookery_services_v1_terminalrequest) | [TerminalTarget](#rookery_services_v1_terminaltarget) | use | not_found, permission_denied, failed_precondition | Where and how to open a shell in a service's container. Needs manage on it. (idempotent) |

## Service 2: Volumes {#rookery_services_v1_service_2_volumes}

Volumes on the hosts' Docker engines. Needs manage on the host to change them.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 40 | `list` | [VolumeQuery](#rookery_services_v1_volumequery) | list&lt;[Volume](#rookery_services_v1_volume)> | use | not_found, failed_precondition | A host's volumes, by name. (idempotent) |
| 41 | `get` | [VolumeRef](#rookery_services_v1_volumeref) | [Volume](#rookery_services_v1_volume) | use | not_found, failed_precondition | One volume, measured. (idempotent) |
| 42 | `create` | [CreateVolume](#rookery_services_v1_createvolume) | [Volume](#rookery_services_v1_volume) | use | invalid_argument, not_found, already_exists, permission_denied, failed_precondition | Makes a volume labelled as Rookery's on a host. |
| 43 | `update` | [VolumeUpdate](#rookery_services_v1_volumeupdate) | [Volume](#rookery_services_v1_volume) | use | not_found, permission_denied | Changes whether a volume is kept. |
| 44 | `remove` | [VolumeRef](#rookery_services_v1_volumeref) | unit | use | not_found, permission_denied, failed_precondition | Removes a volume. Refused while a container or a service's deployed revision mounts it. |
| 45 | `prune` | [PruneVolumes](#rookery_services_v1_prunevolumes) | list&lt;string> | use | not_found, permission_denied, failed_precondition | Removes Rookery's volumes on a host that nothing mounts and no service's deployed revision names, and answers their names. |

## Types {#rookery_services_v1_types}

### Principal {#rookery_services_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_services_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_services_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Labels {#rookery_services_v1_labels}

alias 67. Free key-value labels.

Encoded as map&lt;string, string>.

### HostId {#rookery_services_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### JobId {#rookery_services_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### Level {#rookery_services_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_services_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_services_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_services_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### Value {#rookery_services_v1_value}

union 79. A value whose type is known only at run time, like JSON with bytes, times and ids.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `null` | unit | No value. |
| 1 | `bool` | bool | true or false. |
| 2 | `int` | int | A signed 64-bit integer. |
| 3 | `float` | float64 | A 64-bit float. |
| 4 | `text` | string | A text string. |
| 5 | `bytes` | bytes | A byte string. |
| 6 | `time` | timestamp | A point in time. |
| 7 | `uuid` | uuid | A UUID. |
| 8 | `list` | list&lt;[Value](#rookery_services_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_services_v1_valuemap) | Values by name. |

### ValueMap {#rookery_services_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_services_v1_value)>.

### Problem {#rookery_services_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_services_v1_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_services_v1_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_services_v1_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_services_v1_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_services_v1_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_services_v1_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_services_v1_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_services_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_services_v1_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_services_v1_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_services_v1_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_services_v1_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_services_v1_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_services_v1_level) | The level it needs. |

### Retry {#rookery_services_v1_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_services_v1_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_services_v1_errordetail), optional | Typed details. |

### LogLevel {#rookery_services_v1_loglevel}

enum 89. How much a log item matters.

| Sigil | Value | |
|---|---|---|
| 67 | `debug` | Detail for debugging. |
| 68 | `info` | Normal progress. |
| 69 | `warn` | Something to look at. |
| 70 | `error` | Something failed. |

### LogItem {#rookery_services_v1_logitem}

struct 90. One item of a log: a job's, an apply's, a provisioner's.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the log, from 1. Pass it as after to read on from it. |
| 1 | `at` | timestamp | When it was written. |
| 2 | `level` | [LogLevel](#rookery_services_v1_loglevel) | How much it matters. |
| 3 | `text` | string | The line, without its newline. |
| 4 | `fields` | [ValueMap](#rookery_services_v1_valuemap), optional | Structured data that goes with it, such as the task of an apply. |

### Protocol {#rookery_services_v1_protocol}

enum 92. A transport protocol.

| Sigil | Value | |
|---|---|---|
| 71 | `tcp` | TCP. |
| 72 | `udp` | UDP. |

### SecretRef {#rookery_services_v1_secretref}

struct 400. A secret of rookery.secrets, global, in the namespace rookery.services. Its value is read only when deploying.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | The secret's name. |

### EnvValue {#rookery_services_v1_envvalue}

union 401. A variable's value.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `literal` | string | The value itself, kept in the spec. |
| 1 | `secret` | [SecretRef](#rookery_services_v1_secretref) | A secret's value. It never goes in the spec, the Compose file, a log or a command line. |

### EnvVar {#rookery_services_v1_envvar}

struct 402. A variable of the container's environment.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name: letters, digits and _, not starting with a digit. |
| 1 | `value` | [EnvValue](#rookery_services_v1_envvalue) | Its value. |

### PortBind {#rookery_services_v1_portbind}

enum 403. Where on the host a port is published.

| Sigil | Value | |
|---|---|---|
| 400 | `mesh` | The host's mesh address: only the mesh reaches it. |
| 401 | `local` | 127.0.0.1: only the host itself. |
| 402 | `public` | 0.0.0.0: every network of the host. Docker's rules bypass the host's firewall. |

### PortSpec {#rookery_services_v1_portspec}

struct 404. A container port published on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `container` | uint | The port in the container. |
| 1 | `host` | uint, optional | The port on the host; the container's by default. |
| 2 | `protocol` | [Protocol](#rookery_services_v1_protocol), optional | tcp by default. |
| 3 | `bind` | [PortBind](#rookery_services_v1_portbind), optional | mesh by default. |

### MountKind {#rookery_services_v1_mountkind}

enum 405. What a mount is.

| Sigil | Value | |
|---|---|---|
| 403 | `named` | A volume of the host's engine that Rookery manages (Volumes). |
| 404 | `bind` | A folder or file of the host. |
| 405 | `tmpfs` | Memory, gone when the container stops. |

### MountSpec {#rookery_services_v1_mountspec}

struct 406. Something mounted in the container.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | [MountKind](#rookery_services_v1_mountkind) | What it is. |
| 1 | `target` | string | Where in the container, an absolute path. |
| 2 | `volume` | string, optional | For named: the volume's name. It is made with the service's deploy when it is not there. |
| 3 | `source` | string, optional | For bind: the absolute path on the host. |
| 4 | `readOnly` | bool | Mount it read-only. |
| 5 | `sizeBytes` | uint, optional | For tmpfs: its size. No limit by default. |

### FileSpec {#rookery_services_v1_filespec}

struct 407. A file put in the container, written beside the Compose file and mounted read-only.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Where in the container, an absolute path. |
| 1 | `content` | string | Its content. |
| 2 | `mode` | uint, optional | Its mode; 0644 by default. |

### RestartPolicy {#rookery_services_v1_restartpolicy}

enum 408. When Docker restarts the container.

| Sigil | Value | |
|---|---|---|
| 406 | `no` | Never. |
| 407 | `onFailure` | When it exits with an error. |
| 408 | `unlessStopped` | Always, unless someone stopped it. |
| 409 | `always` | Always. |

### HealthSpec {#rookery_services_v1_healthspec}

struct 409. A health check.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `command` | list&lt;string> | What to run in the container: a program and its arguments, or one item that runs in a shell. |
| 1 | `intervalMs` | uint, optional | How often; 30 s by default. |
| 2 | `timeoutMs` | uint, optional | How long one check may take; 30 s by default. |
| 3 | `retries` | uint, optional | How many failures in a row make it unhealthy; 3 by default. |
| 4 | `startPeriodMs` | uint, optional | How long failures do not count after a start. |

### ServiceSpec {#rookery_services_v1_servicespec}

struct 410. What a service runs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `image` | string | The image, such as nginx:1.27. |
| 1 | `digest` | string, optional | Pin the image to this digest, sha256:&lt;64 hex digits>. |
| 2 | `command` | list&lt;string> | The command, replacing the image's. Empty: the image's. |
| 3 | `entrypoint` | list&lt;string> | The entrypoint, replacing the image's. Empty: the image's. |
| 4 | `env` | list&lt;[EnvVar](#rookery_services_v1_envvar)> | Its environment. |
| 5 | `ports` | list&lt;[PortSpec](#rookery_services_v1_portspec)> | Ports published on the host. |
| 6 | `mounts` | list&lt;[MountSpec](#rookery_services_v1_mountspec)> | Volumes, host folders and tmpfs mounts. |
| 7 | `files` | list&lt;[FileSpec](#rookery_services_v1_filespec)> | Files put in the container. |
| 8 | `restart` | [RestartPolicy](#rookery_services_v1_restartpolicy), optional | When Docker restarts it; unlessStopped by default. |
| 9 | `health` | [HealthSpec](#rookery_services_v1_healthspec), optional | Its health check. Absent: the image's. |
| 10 | `cpus` | float64, optional | At most this many CPUs. |
| 11 | `memoryBytes` | uint, optional | At most this much memory. |
| 12 | `user` | string, optional | Who the process runs as, user&#91;:group&#93; by name or id. The image's by default. |
| 13 | `workdir` | string, optional | The folder it starts in. The image's by default. |
| 14 | `compose` | string, optional | Compose YAML that replaces the file Rookery renders from the fields above. Advanced: secrets in env are still given to docker compose, as $&#123;NAME}. |

### ServiceState {#rookery_services_v1_servicestate}

enum 411. How a service is doing. Readers treat values they don't know as unknown.

| Sigil | Value | |
|---|---|---|
| 410 | `draft` | Never deployed. |
| 411 | `deploying` | A job is changing it. |
| 412 | `running` | Every container runs, and is healthy when it has a check. |
| 413 | `stopped` | Its containers are stopped. |
| 414 | `degraded` | Some containers run, or one is unhealthy or restarting. |
| 415 | `failed` | Its last deploy failed, or its containers exited with an error. |
| 416 | `unknown` | Its host does not answer. |

### Deployed {#rookery_services_v1_deployed}

struct 412. A service's last deploy.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | The revision deployed. |
| 1 | `at` | timestamp | When it ended. |
| 2 | `ok` | bool | Whether it succeeded. |
| 3 | `job` | [JobId](#rookery_services_v1_jobid), optional | Its job. |

### Service {#rookery_services_v1_service}

struct 413. A service.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | Its id, which never changes. |
| 1 | `name` | string | Its name, unique on its host. It can change. |
| 2 | `host` | [HostId](#rookery_services_v1_hostid) | The host it runs on. |
| 3 | `revision` | uint | Its latest revision. |
| 4 | `deployed` | [Deployed](#rookery_services_v1_deployed), optional | Its last deploy. Absent before the first. |
| 5 | `state` | [ServiceState](#rookery_services_v1_servicestate) | How it is doing, as Rookery last saw it. |
| 6 | `image` | string | The image of its latest revision. |
| 7 | `createdAt` | timestamp | When it was made. |
| 8 | `updatedAt` | timestamp | When its spec or name last changed. |
| 9 | `level` | [Level](#rookery_services_v1_level) | The caller's level on it. |
| 10 | `problem` | [Failure](#rookery_services_v1_failure), optional | What went wrong last. |

### ServiceQuery {#rookery_services_v1_servicequery}

struct 414. Which services.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid), optional | Only this host's. |
| 1 | `text` | string, optional | Only those whose name contains this. |
| 2 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 3 | `after` | [Cursor](#rookery_services_v1_cursor), optional | Go on after this position, from next of the previous page. |

### ServicePage {#rookery_services_v1_servicepage}

struct 415. A page of services, by name.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `services` | list&lt;[Service](#rookery_services_v1_service)> | The services the caller may view. |
| 1 | `next` | [Cursor](#rookery_services_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### CreateService {#rookery_services_v1_createservice}

struct 416. A service to make. It is not deployed until deploy.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name: 1 to 63 lowercase letters, digits and -, starting with a letter or digit. |
| 1 | `host` | [HostId](#rookery_services_v1_hostid) | The host. It needs docker/engine applied to deploy. |
| 2 | `spec` | [ServiceSpec](#rookery_services_v1_servicespec) | Its first revision. |

### PutSpec {#rookery_services_v1_putspec}

struct 417. A new revision of a service's spec.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `base` | uint | The revision this was edited from. The put is aborted when another came after it. |
| 2 | `spec` | [ServiceSpec](#rookery_services_v1_servicespec) | The spec. |
| 3 | `note` | string, optional | What changed, for people. |

### Revision {#rookery_services_v1_revision}

struct 418. A service's spec at one revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `service` | uuid | The service. |
| 1 | `revision` | uint | Its number, from 1. |
| 2 | `spec` | [ServiceSpec](#rookery_services_v1_servicespec) | The spec. |
| 3 | `at` | timestamp | When it was saved. |
| 4 | `by` | [Principal](#rookery_services_v1_principal) | Who saved it. |
| 5 | `note` | string, optional | What changed. |

### RevisionAt {#rookery_services_v1_revisionat}

struct 419. One revision of a service.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `revision` | uint | The revision. |

### RevisionQuery {#rookery_services_v1_revisionquery}

struct 420. A service's revisions, newest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `before` | uint, optional | Only those before this revision. |
| 2 | `limit` | uint, optional | At most this many; 100 by default. |

### ServiceUpdate {#rookery_services_v1_serviceupdate}

struct 421. Changes to a service's record. Absent fields stay.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `name` | string, optional | A new name. |

### DeployRequest {#rookery_services_v1_deployrequest}

struct 422. A deploy of a service.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `revision` | uint, optional | The revision; the latest by default. |
| 2 | `pull` | bool | Pull the image even when the host has it. |

### RollbackRequest {#rookery_services_v1_rollbackrequest}

struct 423. Deploying an earlier revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `revision` | uint, optional | The revision; by default the one deployed before the current one. |

### RemoveService {#rookery_services_v1_removeservice}

struct 424. A service to remove.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `keepVolumes` | bool, optional | Keep the named volumes it mounts (true), or remove those no other service mounts (false). Absent: each volume's keep decides. |

### ContainerState {#rookery_services_v1_containerstate}

enum 425. What a container is doing. Readers treat values they don't know as unknown.

| Sigil | Value | |
|---|---|---|
| 417 | `created` | Made, never started. |
| 418 | `running` | Running. |
| 419 | `paused` | Paused. |
| 420 | `restarting` | Restarting. |
| 421 | `exited` | Its process ended. |
| 422 | `dead` | Broken. |
| 423 | `removing` | Being removed. |
| 424 | `unknown` | The engine said something else. |

### ContainerHealth {#rookery_services_v1_containerhealth}

enum 426. A container's health check.

| Sigil | Value | |
|---|---|---|
| 425 | `none` | It has none. |
| 426 | `starting` | In its start period. |
| 427 | `healthy` | Passing. |
| 428 | `unhealthy` | Failing. |

### PublishedPort {#rookery_services_v1_publishedport}

struct 427. A container port published on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `container` | uint | The port in the container. |
| 1 | `host` | uint, optional | The port on the host. |
| 2 | `protocol` | [Protocol](#rookery_services_v1_protocol) | tcp or udp. |
| 3 | `address` | string, optional | The host address it is bound to. |
| 4 | `reach` | string, optional | Where to connect to it: the bound address, or the host's mesh address for a port bound to every address. |

### Container {#rookery_services_v1_container}

struct 428. A container of a service.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `id` | string | The engine's id. |
| 2 | `state` | [ContainerState](#rookery_services_v1_containerstate) | What it is doing. |
| 3 | `health` | [ContainerHealth](#rookery_services_v1_containerhealth) | Its health check. |
| 4 | `status` | string | The engine's words for it, such as Up 2 minutes. |
| 5 | `image` | string | Its image. |
| 6 | `exitCode` | int, optional | How it ended, once it has. |
| 7 | `ports` | list&lt;[PublishedPort](#rookery_services_v1_publishedport)> | Its published ports. |

### ServiceStatus {#rookery_services_v1_servicestatus}

struct 429. How a service is doing, read from its host now.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `state` | [ServiceState](#rookery_services_v1_servicestate) | How it is doing. |
| 2 | `containers` | list&lt;[Container](#rookery_services_v1_container)> | Its containers. |
| 3 | `deployedAt` | timestamp, optional | When its host last wrote its Compose file. |
| 4 | `at` | timestamp | When this was read. |
| 5 | `problem` | [Failure](#rookery_services_v1_failure), optional | Why the host could not say, when it could not. |

### ServiceLogs {#rookery_services_v1_servicelogs}

struct 430. Which logs of a service.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `tail` | uint, optional | The last this many lines first; 100 by default. |
| 2 | `follow` | bool | Then each new line, until the caller ends the call. |

### TerminalRequest {#rookery_services_v1_terminalrequest}

struct 431. A shell in a service's container.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | The service. |
| 1 | `container` | string, optional | The container; its first running one by default. |

### TerminalTarget {#rookery_services_v1_terminaltarget}

struct 432. How to open a shell in a container: a session on its host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `facet` | string | The host's facet, host.&lt;32 hex digits>. |
| 2 | `container` | string | The container. |
| 3 | `command` | list&lt;string> | The command for Sessions.open as a terminal (the agent account may use Docker), or Sessions.openPrivileged as root. It runs bash when the container has it, else sh. |

### ServiceHost {#rookery_services_v1_servicehost}

struct 433. A host that can run services.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `name` | string | Its name. |
| 2 | `level` | [Level](#rookery_services_v1_level) | The caller's level on it. |

### Volume {#rookery_services_v1_volume}

struct 440. A volume on a host's Docker engine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `name` | string | Its name, unique on the host. |
| 2 | `driver` | string | Its driver, such as local. |
| 3 | `labels` | [Labels](#rookery_services_v1_labels) | Its labels. rookery.volume=&lt;name> marks Rookery's. |
| 4 | `managed` | bool | Whether it is Rookery's. |
| 5 | `owner` | string, optional | The uid:gid it was made for. |
| 6 | `sizeBytes` | uint, optional | How much it holds, when measured. |
| 7 | `services` | list&lt;uuid> | The services whose deployed revision mounts it. |
| 8 | `containers` | list&lt;string> | The containers that mount it now. |
| 9 | `keep` | bool | Keep it when a service that mounts it is removed. |
| 10 | `createdAt` | timestamp, optional | When it was made. |

### VolumeQuery {#rookery_services_v1_volumequery}

struct 441. Which volumes of a host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `all` | bool | Every volume of its engine, not only Rookery's. |
| 2 | `sizes` | bool | Measure how much each holds, which takes longer. |

### VolumeRef {#rookery_services_v1_volumeref}

struct 442. A volume.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `name` | string | Its name. |

### CreateVolume {#rookery_services_v1_createvolume}

struct 443. A volume to make.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `name` | string | Its name: letters, digits, _, . and -, starting with a letter or digit. |
| 2 | `owner` | string, optional | uid:gid to give its root folder, for images that do not run as root. |
| 3 | `labels` | [Labels](#rookery_services_v1_labels) | More labels. |
| 4 | `keep` | bool, optional | Keep it when a service that mounts it is removed; true by default. |

### VolumeUpdate {#rookery_services_v1_volumeupdate}

struct 444. Changes to a volume's record. Absent fields stay.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `name` | string | The volume. |
| 2 | `keep` | bool, optional | Keep it when a service that mounts it is removed. |

### PruneVolumes {#rookery_services_v1_prunevolumes}

struct 445. Removing a host's orphaned volumes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_services_v1_hostid) | The host. |
| 1 | `dryRun` | bool | Only say which would go. |
