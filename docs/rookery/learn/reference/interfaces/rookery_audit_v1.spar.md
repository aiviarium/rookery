# rookery.audit@1 {#rookery_audit_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The record of what was done, by whom, to what.

- Version: 1.0.0
- Implemented by: rookery.audit on node rookery
- Hash: `01a319112a1f68c14dbb579e196ddfee4dea9df2ef834e1b5c6d773ea7b2de65c3`
- Vectors: vectors/rookery.audit@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Audit {#rookery_audit_v1_service_0_audit}

The audit record.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [AuditQuery](#rookery_audit_v1_auditquery) | [AuditPage](#rookery_audit_v1_auditpage) | manage |  | Entries of the record, newest first. (idempotent) |
| 1 | `follow` | [AuditFollow](#rookery_audit_v1_auditfollow) | stream&lt;[AuditEntry](#rookery_audit_v1_auditentry)> | manage |  | Entries as they are recorded, until the caller ends the call. |
| 2 | `record` | [AuditRecord](#rookery_audit_v1_auditrecord) | uint | use | invalid_argument, permission_denied | Records something the caller did, and answers its seq. |

## Types {#rookery_audit_v1_types}

### Principal {#rookery_audit_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_audit_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_audit_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Level {#rookery_audit_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### Value {#rookery_audit_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_audit_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_audit_v1_valuemap) | Values by name. |

### ValueMap {#rookery_audit_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_audit_v1_value)>.

### Problem {#rookery_audit_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_audit_v1_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_audit_v1_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_audit_v1_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_audit_v1_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_audit_v1_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_audit_v1_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_audit_v1_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_audit_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_audit_v1_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_audit_v1_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_audit_v1_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_audit_v1_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_audit_v1_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_audit_v1_level) | The level it needs. |

### Retry {#rookery_audit_v1_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_audit_v1_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_audit_v1_errordetail), optional | Typed details. |

### AuditEntry {#rookery_audit_v1_auditentry}

struct 128. One thing done.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the record. |
| 1 | `at` | timestamp | When. |
| 2 | `actor` | [Principal](#rookery_audit_v1_principal) | Who did it. |
| 3 | `via` | [Principal](#rookery_audit_v1_principal), optional | The node it came through, when that is not the actor. |
| 4 | `action` | string | What, such as rookery.hosts.remove. |
| 5 | `subject` | [Uri](#rookery_audit_v1_uri), optional | What it was done to. |
| 6 | `details` | [ValueMap](#rookery_audit_v1_valuemap) | More about it. Never secrets. |
| 7 | `outcome` | [Failure](#rookery_audit_v1_failure), optional | Why it failed. Absent: it succeeded. |

### AuditQuery {#rookery_audit_v1_auditquery}

struct 129. Which entries, newest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `actor` | [Principal](#rookery_audit_v1_principal), optional | Only this actor's. |
| 1 | `actions` | list&lt;string> | Only these actions, or prefixes ending in *. Empty: all. |
| 2 | `subject` | [Uri](#rookery_audit_v1_uri), optional | Only those on this subject. |
| 3 | `since` | timestamp, optional | Not before this. |
| 4 | `until` | timestamp, optional | Before this. |
| 5 | `failedOnly` | bool | Only those that failed. |
| 6 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 7 | `after` | [Cursor](#rookery_audit_v1_cursor), optional | Go on after this position, from next of the previous page. |

### AuditPage {#rookery_audit_v1_auditpage}

struct 130. A page of entries.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `entries` | list&lt;[AuditEntry](#rookery_audit_v1_auditentry)> | The entries. |
| 1 | `next` | [Cursor](#rookery_audit_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### AuditFollow {#rookery_audit_v1_auditfollow}

struct 131. Following the record.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `after` | uint, optional | Entries after this seq first. Absent: only new ones. |
| 1 | `actions` | list&lt;string> | Only these actions, or prefixes ending in *. Empty: all. |

### AuditRecord {#rookery_audit_v1_auditrecord}

struct 132. Something the caller did, to record.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `action` | string | What, in the caller's namespace. |
| 1 | `subject` | [Uri](#rookery_audit_v1_uri), optional | What it was done to. |
| 2 | `onBehalfOf` | [Principal](#rookery_audit_v1_principal), optional | The person the caller acted for, when Rookery passed them on. |
| 3 | `details` | [ValueMap](#rookery_audit_v1_valuemap) | More about it. Never secrets. |
| 4 | `outcome` | [Failure](#rookery_audit_v1_failure), optional | Why it failed. |
