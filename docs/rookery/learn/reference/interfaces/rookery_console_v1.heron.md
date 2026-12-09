# rookery.console@1 {#rookery_console_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

A sketch: views composed from several facets for the console's pages, one call each.

- Version: 1.1.0
- Implemented by: rookery.console on node rookery
- Hash: `013522cfcbf6042d5b6645278515d64bb09a5181e43164a68c28869f0516c6d553`
- Vectors: vectors/rookery.console@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Console {#rookery_console_v1_service_0_console}

Views for the console.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `hostPage` | [HostId](#rookery_console_v1_hostid) | [HostPage](#rookery_console_v1_hostpage) | use | not_found | Everything a host's page shows, in one call. (idempotent) |
| 1 | `overview` | unit | [Overview](#rookery_console_v1_overview) | use |  | Everything the start page shows, in one call. (idempotent) |

## Types {#rookery_console_v1_types}

### Uri {#rookery_console_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### HostId {#rookery_console_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### JobId {#rookery_console_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### MachineId {#rookery_console_v1_machineid}

alias 72. The id of a machine a provisioner made, a UUIDv7.

Encoded as uuid.

### Level {#rookery_console_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_console_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_console_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_console_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### HostState {#rookery_console_v1_hoststate}

enum 128. How a host is, in short.

| Sigil | Value | |
|---|---|---|
| 128 | `online` | Connected and well. |
| 129 | `degraded` | Connected, with problems. |
| 130 | `offline` | Not connected. |
| 131 | `pending` | Not enrolled yet. |

### HostSummary {#rookery_console_v1_hostsummary}

struct 129. A host, in short.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_console_v1_hostid) | Its id. |
| 1 | `name` | string | Its name. |
| 2 | `state` | [HostState](#rookery_console_v1_hoststate) | How it is. |
| 3 | `lastSeenAt` | timestamp, optional | When it last spoke. |

### UnitSummary {#rookery_console_v1_unitsummary}

struct 130. A unit on a host, in short.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `active` | bool | Whether it runs. |
| 2 | `failed` | bool | Whether it failed. |

### HostPage {#rookery_console_v1_hostpage}

struct 131. What a host's page shows.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostSummary](#rookery_console_v1_hostsummary) | The host. |
| 1 | `machine` | [MachineId](#rookery_console_v1_machineid), optional | The machine it runs on, when a provisioner made it. |
| 2 | `units` | list&lt;[UnitSummary](#rookery_console_v1_unitsummary)> | Its units with problems first, as far as known. |
| 3 | `jobs` | list&lt;[JobRef](#rookery_console_v1_jobref)> | Jobs running on it now. |
| 4 | `level` | [Level](#rookery_console_v1_level) | The caller's level on it. |

### Overview {#rookery_console_v1_overview}

struct 132. What the console's start page shows.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `hosts` | list&lt;[HostSummary](#rookery_console_v1_hostsummary)> | Hosts with problems first, at most 50. |
| 1 | `hostCounts` | map&lt;string, uint> | How many hosts are in each state. |
| 2 | `running` | list&lt;[JobRef](#rookery_console_v1_jobref)> | Jobs running now that the caller may see. |
| 3 | `failed` | list&lt;[JobRef](#rookery_console_v1_jobref)> | Jobs that failed in the last day. |
| 4 | `unread` | uint | The caller's unread notifications. |
