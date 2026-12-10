# rookery.provisioner@1 {#rookery_provisioner_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

An engine adapter on the nest's own engine: describe, check, destroy, power, status, list, logs, exec and first contact through the engine. Each kind it makes is a method the facet adds, createMachine, whose input struct holds the kind's arguments as a struct of the facet's own. Work that takes time streams its progress; Rookery runs it inside its own jobs.

- Version: 1.0.0
- Implemented by: host.&lt;id>.prov.&lt;plugin>.&lt;type>, published by a node's rookeryd for each provisioner type its features offer
- Hash: `010279414f50adb0747db5b7ee83873ee39bc601ae3191472dadc20c2a310bd868`
- Vectors: vectors/rookery.provisioner@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Provisioner {#rookery_provisioner_v1_service_0_provisioner}

Makes and looks after machines on the node's engine.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `describe` | unit | [About](#rookery_provisioner_v1_about) | use |  | What the provisioner is. (idempotent) |
| 1 | `check` | unit | [Health](#rookery_provisioner_v1_health) | use |  | Whether the engine answers and can make machines. (idempotent) |
| 2 | `destroy` | [Target](#rookery_provisioner_v1_target) | stream&lt;[ProvisionEvent](#rookery_provisioner_v1_provisionevent)> | use | failed_precondition | Destroys a machine. One that is gone already is a success. (idempotent) |
| 3 | `setPower` | [PowerRequest](#rookery_provisioner_v1_powerrequest) | stream&lt;[ProvisionEvent](#rookery_provisioner_v1_provisionevent)> | use | not_found, failed_precondition | Starts or stops a machine. (idempotent) |
| 4 | `status` | [Target](#rookery_provisioner_v1_target) | [MachineStatus](#rookery_provisioner_v1_machinestatus) | use |  | What a machine is doing now, with its address and endpoints. (idempotent) |
| 5 | `list` | [ListRequest](#rookery_provisioner_v1_listrequest) | list&lt;[Listed](#rookery_provisioner_v1_listed)> | use |  | Every machine the engine holds with these labels. (idempotent) |
| 6 | `logs` | [LogsRequest](#rookery_provisioner_v1_logsrequest) | stream&lt;[LogItem](#rookery_provisioner_v1_logitem)> | use | not_found, failed_precondition | A machine's console or log: its last lines, then what follows. |
| 7 | `exec` | [ExecRequest](#rookery_provisioner_v1_execrequest) | stream&lt;[ExecEvent](#rookery_provisioner_v1_execevent)> | use | not_found, failed_precondition | Runs a command in a machine and streams its output. |
| 8 | `bootstrap` | [BootstrapRequest](#rookery_provisioner_v1_bootstraprequest) | stream&lt;[ProvisionEvent](#rookery_provisioner_v1_provisionevent)> | use | not_found, failed_precondition, data_loss | Pushes the rookery binary into a new machine through the engine and runs rookery host join. |

## Types {#rookery_provisioner_v1_types}

### Labels {#rookery_provisioner_v1_labels}

alias 67. Free key-value labels.

Encoded as map&lt;string, string>.

### Value {#rookery_provisioner_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_provisioner_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_provisioner_v1_valuemap) | Values by name. |

### ValueMap {#rookery_provisioner_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_provisioner_v1_value)>.

### LogLevel {#rookery_provisioner_v1_loglevel}

enum 89. How much a log item matters.

| Sigil | Value | |
|---|---|---|
| 67 | `debug` | Detail for debugging. |
| 68 | `info` | Normal progress. |
| 69 | `warn` | Something to look at. |
| 70 | `error` | Something failed. |

### LogItem {#rookery_provisioner_v1_logitem}

struct 90. One item of a log: a job's, an apply's, a provisioner's.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the log, from 1. Pass it as after to read on from it. |
| 1 | `at` | timestamp | When it was written. |
| 2 | `level` | [LogLevel](#rookery_provisioner_v1_loglevel) | How much it matters. |
| 3 | `text` | string | The line, without its newline. |
| 4 | `fields` | [ValueMap](#rookery_provisioner_v1_valuemap), optional | Structured data that goes with it, such as the task of an apply. |

### Endpoint {#rookery_provisioner_v1_endpoint}

struct 91. Where something is reached on the network.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Unique within its resource: lowercase letters, digits, -, _ and ., up to 63. |
| 1 | `address` | string | An IP address or a DNS name, as the machine that dials sees it. |
| 2 | `port` | uint | 1 to 65535. |
| 3 | `protocol` | [Protocol](#rookery_provisioner_v1_protocol) | tcp or udp. |
| 4 | `hint` | string, optional | What speaks there, such as http or postgres. For people. |

### Protocol {#rookery_provisioner_v1_protocol}

enum 92. A transport protocol.

| Sigil | Value | |
|---|---|---|
| 71 | `tcp` | TCP. |
| 72 | `udp` | UDP. |

### Progress {#rookery_provisioner_v1_progress}

struct 97. How far some work is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `done` | uint | Units done. |
| 1 | `total` | uint, optional | Units in all, when known. |
| 2 | `note` | string, optional | What it is doing now. |

### About {#rookery_provisioner_v1_about}

struct 128. What a provisioner is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `label` | string | Its name for people. |
| 1 | `description` | string, optional | What it makes. |
| 2 | `version` | string, optional | Its version. |

### Target {#rookery_provisioner_v1_target}

struct 129. One machine the provisioner made.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | The engine's id of it, as createMachine answered. |

### Provisioned {#rookery_provisioner_v1_provisioned}

struct 130. Where a machine stands after some work.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | The engine's id of it. |
| 1 | `state` | [MachineState](#rookery_provisioner_v1_machinestate) | What it is doing. |
| 2 | `address` | string, optional | Where it is reached. |
| 3 | `endpoints` | list&lt;[Endpoint](#rookery_provisioner_v1_endpoint)>, optional | Its endpoints. Absent: unchanged. Present: replaces the list. |

### ProvisionEvent {#rookery_provisioner_v1_provisionevent}

union 131. One event of some work of a provisioner.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `log` | [LogItem](#rookery_provisioner_v1_logitem) | A line of its output. |
| 1 | `progress` | [Progress](#rookery_provisioner_v1_progress) | How far it is. |
| 2 | `done` | [Provisioned](#rookery_provisioner_v1_provisioned) | It ended. Always the last event. |

### PowerState {#rookery_provisioner_v1_powerstate}

enum 132. Whether a machine should run.

| Sigil | Value | |
|---|---|---|
| 128 | `running` | Start it. |
| 129 | `stopped` | Stop it. |

### PowerRequest {#rookery_provisioner_v1_powerrequest}

struct 133. Starting or stopping a machine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `target` | [Target](#rookery_provisioner_v1_target) | The machine. |
| 1 | `state` | [PowerState](#rookery_provisioner_v1_powerstate) | What it should be. |

### MachineStatus {#rookery_provisioner_v1_machinestatus}

struct 134. What a machine is doing, as the engine says.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | The engine's id of it. |
| 1 | `state` | [MachineState](#rookery_provisioner_v1_machinestate) | What it is doing. gone when the engine no longer has it. |
| 2 | `address` | string, optional | Where it is reached. |
| 3 | `endpoints` | list&lt;[Endpoint](#rookery_provisioner_v1_endpoint)>, optional | Its endpoints. Absent: unchanged. |
| 4 | `details` | list&lt;[Detail](#rookery_provisioner_v1_detail)> | What else the engine says of it. |

### ListRequest {#rookery_provisioner_v1_listrequest}

struct 135. Which machines to list.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `labels` | [Labels](#rookery_provisioner_v1_labels) | Only those with all these labels. |

### Listed {#rookery_provisioner_v1_listed}

struct 136. A machine the engine holds.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | The engine's id of it. |
| 1 | `name` | string | Its name. |
| 2 | `state` | [MachineState](#rookery_provisioner_v1_machinestate) | What it is doing. |
| 3 | `labels` | [Labels](#rookery_provisioner_v1_labels) | Its labels. |

### LogsRequest {#rookery_provisioner_v1_logsrequest}

struct 137. A machine's log.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `target` | [Target](#rookery_provisioner_v1_target) | The machine. |
| 1 | `tail` | uint | Start with this many of the last lines. |
| 2 | `follow` | bool | Go on with what comes after them, until the caller ends the call. |

### ExecRequest {#rookery_provisioner_v1_execrequest}

struct 138. A command to run in a machine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `target` | [Target](#rookery_provisioner_v1_target) | The machine. |
| 1 | `command` | list&lt;string> | The program and its arguments, never one line for a shell. |
| 2 | `stdin` | bytes, optional | Its standard input. |

### ExecEvent {#rookery_provisioner_v1_execevent}

union 139. Output of a command, as it comes.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `stdout` | bytes | Bytes of its standard output. |
| 1 | `stderr` | bytes | Bytes of its standard error. |
| 2 | `exit` | int | Its exit status. Always the last event. |

### BootstrapRequest {#rookery_provisioner_v1_bootstraprequest}

struct 140. First contact with a new machine through its engine, with no SSH.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `target` | [Target](#rookery_provisioner_v1_target) | The machine. |
| 1 | `binary` | bytes stream, optional | The rookery binary to push into it. Absent: the nest pushes its own. |
| 2 | `sha256` | bytes | The binary's SHA-256, which the machine checks. |
| 3 | `invite` | string | A host invite for this machine. A secret. |
| 4 | `join` | list&lt;string> | Further arguments for rookery host join. |

### MachineState {#rookery_provisioner_v1_machinestate}

enum 521. What a machine is doing. Readers treat values they don't know as unknown.

| Sigil | Value | |
|---|---|---|
| 524 | `pending` | Being made, or changing. |
| 525 | `running` | Made and running. |
| 526 | `stopped` | Made and stopped. |
| 527 | `failed` | It exists but is broken. |
| 528 | `gone` | It no longer exists. |
| 529 | `unknown` | The engine could not say. |

### ProvisionerState {#rookery_provisioner_v1_provisionerstate}

enum 522. Whether a provisioner can be used now.

| Sigil | Value | |
|---|---|---|
| 530 | `ready` | It answers and can make machines. |
| 531 | `degraded` | It answers but something is wrong; see the message. |
| 532 | `unreachable` | Its engine does not answer. |

### Detail {#rookery_provisioner_v1_detail}

struct 523. A labelled value for people, such as a pool and how full it is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `label` | string | The label. |
| 1 | `value` | string | The value. |

### Health {#rookery_provisioner_v1_health}

struct 524. Whether a provisioner can be used now.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `state` | [ProvisionerState](#rookery_provisioner_v1_provisionerstate) | Whether it can be used. |
| 1 | `message` | string, optional | Why, when it is not ready. |
| 2 | `details` | list&lt;[Detail](#rookery_provisioner_v1_detail)> | What it says of its engine. |
