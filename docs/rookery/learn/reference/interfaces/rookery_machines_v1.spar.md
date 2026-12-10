# rookery.machines@1 {#rookery_machines_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The machines provisioners made, each with the provisioner facet that holds it: create, destroy and power as jobs, refresh, exec, logs, and byte streams to their endpoints.

- Version: 1.0.0
- Implemented by: rookery.machines on node rookery
- Hash: `01fdf0f644e670f44dea63740d66f760dc093c6c728d0d169e9c9bbee2d9fbf364`
- Vectors: vectors/rookery.machines@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Machines {#rookery_machines_v1_service_0_machines}

What provisioners made.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [MachineQuery](#rookery_machines_v1_machinequery) | [MachinePage](#rookery_machines_v1_machinepage) | use |  | The machines the caller may view. (idempotent) |
| 1 | `get` | [MachineId](#rookery_machines_v1_machineid) | [Machine](#rookery_machines_v1_machine) | use | not_found | One machine. (idempotent) |
| 2 | `create` | [CreateMachine](#rookery_machines_v1_createmachine) | [Created](#rookery_machines_v1_created) | use | invalid_argument, not_found, already_exists, permission_denied, unavailable | Makes a machine with a provisioner, as a job. Needs use on the provisioner's facet. |
| 3 | `destroy` | [MachineId](#rookery_machines_v1_machineid) | [JobRef](#rookery_machines_v1_jobref) | use | not_found, permission_denied | Destroys a machine and forgets it, with its host, as a job. Needs manage on it. |
| 4 | `setPower` | [SetPower](#rookery_machines_v1_setpower) | [JobRef](#rookery_machines_v1_jobref) | use | not_found, permission_denied, failed_precondition | Starts or stops a machine, as a job. Needs use on it. |
| 5 | `refresh` | [MachineId](#rookery_machines_v1_machineid) | [Machine](#rookery_machines_v1_machine) | use | not_found | Asks the provisioner now what the machine is doing, and stores it. |
| 6 | `exec` | [ExecRequest](#rookery_machines_v1_execrequest) | [ExecResult](#rookery_machines_v1_execresult) | use | invalid_argument, not_found, permission_denied, failed_precondition | Runs a command in a machine as root through its engine, for at most two minutes. Needs manage on it. |
| 7 | `logs` | [LogsRequest](#rookery_machines_v1_logsrequest) | stream&lt;[LogItem](#rookery_machines_v1_logitem)> | use | not_found, failed_precondition | A machine's console or log: its last lines, then what follows. |
| 8 | `connect` | [ConnectRequest](#rookery_machines_v1_connectrequest) | bytes stream | use | not_found, permission_denied, unavailable | A byte stream to one of a machine's endpoints, dialed from its nest. Needs use on it. |

## Types {#rookery_machines_v1_types}

### Principal {#rookery_machines_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_machines_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_machines_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Labels {#rookery_machines_v1_labels}

alias 67. Free key-value labels.

Encoded as map&lt;string, string>.

### HostId {#rookery_machines_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### JobId {#rookery_machines_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### MachineId {#rookery_machines_v1_machineid}

alias 72. The id of a machine a provisioner made, a UUIDv7.

Encoded as uuid.

### Level {#rookery_machines_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_machines_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_machines_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_machines_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### Value {#rookery_machines_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_machines_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_machines_v1_valuemap) | Values by name. |

### ValueMap {#rookery_machines_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_machines_v1_value)>.

### Problem {#rookery_machines_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_machines_v1_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_machines_v1_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_machines_v1_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_machines_v1_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_machines_v1_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_machines_v1_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_machines_v1_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_machines_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_machines_v1_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_machines_v1_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_machines_v1_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_machines_v1_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_machines_v1_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_machines_v1_level) | The level it needs. |

### Retry {#rookery_machines_v1_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_machines_v1_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_machines_v1_errordetail), optional | Typed details. |

### LogLevel {#rookery_machines_v1_loglevel}

enum 89. How much a log item matters.

| Sigil | Value | |
|---|---|---|
| 67 | `debug` | Detail for debugging. |
| 68 | `info` | Normal progress. |
| 69 | `warn` | Something to look at. |
| 70 | `error` | Something failed. |

### LogItem {#rookery_machines_v1_logitem}

struct 90. One item of a log: a job's, an apply's, a provisioner's.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the log, from 1. Pass it as after to read on from it. |
| 1 | `at` | timestamp | When it was written. |
| 2 | `level` | [LogLevel](#rookery_machines_v1_loglevel) | How much it matters. |
| 3 | `text` | string | The line, without its newline. |
| 4 | `fields` | [ValueMap](#rookery_machines_v1_valuemap), optional | Structured data that goes with it, such as the task of an apply. |

### Endpoint {#rookery_machines_v1_endpoint}

struct 91. Where something is reached on the network.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Unique within its resource: lowercase letters, digits, -, _ and ., up to 63. |
| 1 | `address` | string | An IP address or a DNS name, as the machine that dials sees it. |
| 2 | `port` | uint | 1 to 65535. |
| 3 | `protocol` | [Protocol](#rookery_machines_v1_protocol) | tcp or udp. |
| 4 | `hint` | string, optional | What speaks there, such as http or postgres. For people. |

### Protocol {#rookery_machines_v1_protocol}

enum 92. A transport protocol.

| Sigil | Value | |
|---|---|---|
| 71 | `tcp` | TCP. |
| 72 | `udp` | UDP. |

### Machine {#rookery_machines_v1_machine}

struct 128. A machine a provisioner made.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [MachineId](#rookery_machines_v1_machineid) | Its id. |
| 1 | `name` | string | Its name. |
| 2 | `provisioner` | string | The provisioner facet that holds it. |
| 3 | `host` | [HostId](#rookery_machines_v1_hostid), optional | The host it is the machine of. |
| 4 | `externalId` | string, optional | The engine's id of it. |
| 5 | `state` | [MachineState](#rookery_machines_v1_machinestate) | What it was doing when last checked. |
| 6 | `address` | string, optional | Where it is reached. |
| 7 | `endpoints` | list&lt;[Endpoint](#rookery_machines_v1_endpoint)> | Its endpoints, which connect dials. |
| 8 | `arguments` | [ValueMap](#rookery_machines_v1_valuemap) | The values of its provisioner's createMachine arguments, by field name. |
| 9 | `createdAt` | timestamp | When it was made. |
| 10 | `checkedAt` | timestamp, optional | When its state was last asked. |
| 11 | `problem` | [Failure](#rookery_machines_v1_failure), optional | What went wrong last, until it is fixed. |
| 12 | `level` | [Level](#rookery_machines_v1_level) | The caller's level on it. |

### MachineQuery {#rookery_machines_v1_machinequery}

struct 129. Which machines.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `provisioner` | string, optional | Only this provisioner facet's. |
| 1 | `host` | [HostId](#rookery_machines_v1_hostid), optional | Only this host's machine. |
| 2 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 3 | `after` | [Cursor](#rookery_machines_v1_cursor), optional | Go on after this position, from next of the previous page. |

### MachinePage {#rookery_machines_v1_machinepage}

struct 130. A page of machines, by name.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `machines` | list&lt;[Machine](#rookery_machines_v1_machine)> | The machines the caller may view. |
| 1 | `next` | [Cursor](#rookery_machines_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### NewHost {#rookery_machines_v1_newhost}

struct 131. The host a new machine becomes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `type` | [HostType](#rookery_machines_v1_hosttype) | Its type. |
| 2 | `features` | list&lt;string> | Plugin features for its profile, as plugin/feature, with their default config. |
| 3 | `labels` | [Labels](#rookery_machines_v1_labels) | Its labels. |
| 4 | `featureUses` | list&lt;[FeatureUse](#rookery_machines_v1_featureuse)>, optional | Plugin features with their config, applied after features, in this order. |

### CreateMachine {#rookery_machines_v1_createmachine}

struct 132. A machine to make.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `provisioner` | string | The provisioner facet. |
| 2 | `arguments` | [ValueMap](#rookery_machines_v1_valuemap) | Values of the fields of its createMachine arguments struct, by name; the hub converts each to the field's type. |
| 3 | `host` | [NewHost](#rookery_machines_v1_newhost), optional | The host it becomes, which joins and is applied when it runs. |

### Created {#rookery_machines_v1_created}

struct 133. A machine being made.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `machine` | [MachineId](#rookery_machines_v1_machineid) | Its id. |
| 1 | `host` | [HostId](#rookery_machines_v1_hostid), optional | The host it becomes. |
| 2 | `job` | [JobRef](#rookery_machines_v1_jobref) | The job that makes it. |

### PowerState {#rookery_machines_v1_powerstate}

enum 134. Whether a machine should run.

| Sigil | Value | |
|---|---|---|
| 128 | `running` | Start it. |
| 129 | `stopped` | Stop it. |

### SetPower {#rookery_machines_v1_setpower}

struct 135. Starting or stopping a machine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [MachineId](#rookery_machines_v1_machineid) | The machine. |
| 1 | `state` | [PowerState](#rookery_machines_v1_powerstate) | What it should be. |

### LogsRequest {#rookery_machines_v1_logsrequest}

struct 136. A machine's log.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [MachineId](#rookery_machines_v1_machineid) | The machine. |
| 1 | `tail` | uint | Start with this many of the last lines. |
| 2 | `follow` | bool | Go on with what follows. |

### ConnectRequest {#rookery_machines_v1_connectrequest}

struct 137. A connection to a machine's endpoint.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [MachineId](#rookery_machines_v1_machineid) | The machine. |
| 1 | `endpoint` | string | The endpoint's name, or its port. |
| 2 | `data` | bytes stream | What the caller sends, until it ends the call. |

### ExecRequest {#rookery_machines_v1_execrequest}

struct 138. A command to run in a machine, through its engine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [MachineId](#rookery_machines_v1_machineid) | The machine. |
| 1 | `command` | list&lt;string> | The program and its arguments. |

### ExecResult {#rookery_machines_v1_execresult}

struct 139. How a command ended.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `exit` | int | Its exit status. |
| 1 | `stdout` | bytes | Its standard output, at most 1 MiB. |
| 2 | `stderr` | bytes | Its standard error, at most 1 MiB. |

### FeatureUse {#rookery_machines_v1_featureuse}

struct 140. A plugin feature for a new host's profile, as rookery.profiles has it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `feature` | string | The feature, as plugin/feature. |
| 1 | `config` | [ValueMap](#rookery_machines_v1_valuemap) | Its config: a value of the feature's Config, by field name. A field left out takes its rookery.ui.default. |

### MachineState {#rookery_machines_v1_machinestate}

enum 521. What a machine is doing. Readers treat values they don't know as unknown.

| Sigil | Value | |
|---|---|---|
| 524 | `pending` | Being made, or changing. |
| 525 | `running` | Made and running. |
| 526 | `stopped` | Made and stopped. |
| 527 | `failed` | It exists but is broken. |
| 528 | `gone` | It no longer exists. |
| 529 | `unknown` | The engine could not say. |

### HostType {#rookery_machines_v1_hosttype}

enum 560. What Rookery does with a host. Readers handle values they don't know.

| Sigil | Value | |
|---|---|---|
| 560 | `managed` | rookeryd and box: sessions, files, units, logs, actions and secrets. |
| 561 | `nest` | Also applying, roll-outs and plugin features, such as engines that host machines. |
| 562 | `workstation` | The whole profile: accounts, the desktop and what plugins install. |
