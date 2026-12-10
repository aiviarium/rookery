# rookery.jobs@1 {#rookery_jobs_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Jobs and how to follow them, and leases with fences.

- Version: 1.0.0
- Implemented by: rookery.jobs on node rookery
- Hash: `01c84a693601606cc8091ecb2c8f22cc06d64c0a9a2d81e066c3a5e1a17ff75ee7`
- Vectors: vectors/rookery.jobs@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Jobs {#rookery_jobs_v1_service_0_jobs}

Jobs and how to follow them.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `get` | [JobId](#rookery_jobs_v1_jobid) | [Job](#rookery_jobs_v1_job) | use | not_found | One job. (idempotent) |
| 1 | `list` | [JobQuery](#rookery_jobs_v1_jobquery) | [JobPage](#rookery_jobs_v1_jobpage) | use |  | The jobs the caller may see, newest first. (idempotent) |
| 2 | `watch` | [WatchJob](#rookery_jobs_v1_watchjob) | stream&lt;[JobEvent](#rookery_jobs_v1_jobevent)> | use | not_found | A job's state, then its log and progress as they come, until it ends or the caller ends the call. |
| 3 | `log` | [LogRequest](#rookery_jobs_v1_logrequest) | [LogPage](#rookery_jobs_v1_logpage) | use | not_found | A part of a job's log after a seq. (idempotent) |
| 4 | `cancel` | [JobId](#rookery_jobs_v1_jobid) | [Job](#rookery_jobs_v1_job) | use | not_found, permission_denied | Cancels a job: a queued one at once, a running one at its next check. (idempotent) |
| 5 | `retry` | [JobId](#rookery_jobs_v1_jobid) | [JobRef](#rookery_jobs_v1_jobref) | use | not_found, permission_denied, failed_precondition | Runs a failed or cancelled job again with the same parameters, as a new job. |
| 6 | `enqueue` | [Enqueue](#rookery_jobs_v1_enqueue) | [JobRef](#rookery_jobs_v1_jobref) | use | invalid_argument, permission_denied | Starts a job of a kind. |

## Service 2: Leases {#rookery_jobs_v1_service_2_leases}

Leases with fences, for one worker at a time.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 30 | `acquire` | [LeaseRequest](#rookery_jobs_v1_leaserequest) | [Lease](#rookery_jobs_v1_lease) | use | aborted | Takes a lease that is free or lapsed, with a new fence. |
| 31 | `renew` | [LeaseRenew](#rookery_jobs_v1_leaserenew) | [Lease](#rookery_jobs_v1_lease) | use | aborted | Extends a lease the caller holds at its fence. |
| 32 | `release` | [LeaseRelease](#rookery_jobs_v1_leaserelease) | unit | use |  | Gives up a lease the caller holds. (idempotent) |
| 33 | `inspect` | string | [LeaseState](#rookery_jobs_v1_leasestate) | use |  | Who holds a lease, at which fence, until when. (idempotent) |

## Types {#rookery_jobs_v1_types}

### Principal {#rookery_jobs_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_jobs_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_jobs_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### JobId {#rookery_jobs_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### Level {#rookery_jobs_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_jobs_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_jobs_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_jobs_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### Value {#rookery_jobs_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_jobs_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_jobs_v1_valuemap) | Values by name. |

### ValueMap {#rookery_jobs_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_jobs_v1_value)>.

### Problem {#rookery_jobs_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_jobs_v1_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_jobs_v1_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_jobs_v1_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_jobs_v1_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_jobs_v1_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_jobs_v1_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_jobs_v1_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_jobs_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_jobs_v1_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_jobs_v1_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_jobs_v1_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_jobs_v1_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_jobs_v1_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_jobs_v1_level) | The level it needs. |

### Retry {#rookery_jobs_v1_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_jobs_v1_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_jobs_v1_errordetail), optional | Typed details. |

### LogLevel {#rookery_jobs_v1_loglevel}

enum 89. How much a log item matters.

| Sigil | Value | |
|---|---|---|
| 67 | `debug` | Detail for debugging. |
| 68 | `info` | Normal progress. |
| 69 | `warn` | Something to look at. |
| 70 | `error` | Something failed. |

### LogItem {#rookery_jobs_v1_logitem}

struct 90. One item of a log: a job's, an apply's, a provisioner's.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the log, from 1. Pass it as after to read on from it. |
| 1 | `at` | timestamp | When it was written. |
| 2 | `level` | [LogLevel](#rookery_jobs_v1_loglevel) | How much it matters. |
| 3 | `text` | string | The line, without its newline. |
| 4 | `fields` | [ValueMap](#rookery_jobs_v1_valuemap), optional | Structured data that goes with it, such as the task of an apply. |

### Progress {#rookery_jobs_v1_progress}

struct 97. How far some work is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `done` | uint | Units done. |
| 1 | `total` | uint, optional | Units in all, when known. |
| 2 | `note` | string, optional | What it is doing now. |

### JobState {#rookery_jobs_v1_jobstate}

enum 128. Where a job is. Readers treat values they don't know as running.

| Sigil | Value | |
|---|---|---|
| 128 | `queued` | Waiting for a worker or for its time. |
| 129 | `running` | A worker runs it. |
| 130 | `succeeded` | It ended well. |
| 131 | `failed` | It ended badly, after its last attempt. |
| 132 | `cancelled` | It was cancelled. |

### Job {#rookery_jobs_v1_job}

struct 129. A job.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_jobs_v1_jobid) | Its id. |
| 1 | `kind` | string | What it does, such as apply. |
| 2 | `subject` | [Uri](#rookery_jobs_v1_uri), optional | What it works on. |
| 3 | `state` | [JobState](#rookery_jobs_v1_jobstate) | Where it is. |
| 4 | `params` | [ValueMap](#rookery_jobs_v1_valuemap) | Its parameters. |
| 5 | `result` | [Value](#rookery_jobs_v1_value), optional | What it gave, once it succeeded. |
| 6 | `failure` | [Failure](#rookery_jobs_v1_failure), optional | Why it failed. |
| 7 | `progress` | [Progress](#rookery_jobs_v1_progress), optional | How far it is. |
| 8 | `attempt` | uint | Its attempt, from 1. |
| 9 | `maxAttempts` | uint | How many attempts it gets. |
| 10 | `cancelRequested` | bool | Whether someone asked it to stop. |
| 11 | `logSize` | uint | The seq of its last log item. |
| 12 | `createdAt` | timestamp | When it was made. |
| 13 | `createdBy` | [Principal](#rookery_jobs_v1_principal) | Who made it. |
| 14 | `runAt` | timestamp, optional | When it may start, for a delayed job. |
| 15 | `startedAt` | timestamp, optional | When its attempt started. |
| 16 | `finishedAt` | timestamp, optional | When it ended. |
| 17 | `parent` | [JobId](#rookery_jobs_v1_jobid), optional | The job that started it, such as a roll-out for each host's apply. |

### JobQuery {#rookery_jobs_v1_jobquery}

struct 130. Which jobs, newest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kinds` | list&lt;string> | Only these kinds. Empty: all. |
| 1 | `subject` | [Uri](#rookery_jobs_v1_uri), optional | Only jobs on this subject. |
| 2 | `states` | list&lt;[JobState](#rookery_jobs_v1_jobstate)> | Only these states. Empty: all. |
| 3 | `createdBy` | [Principal](#rookery_jobs_v1_principal), optional | Only jobs this principal made. |
| 4 | `parent` | [JobId](#rookery_jobs_v1_jobid), optional | Only the jobs this one started. |
| 5 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 6 | `after` | [Cursor](#rookery_jobs_v1_cursor), optional | Go on after this position, from next of the previous page. |

### JobPage {#rookery_jobs_v1_jobpage}

struct 131. A page of jobs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `jobs` | list&lt;[Job](#rookery_jobs_v1_job)> | The jobs. |
| 1 | `next` | [Cursor](#rookery_jobs_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### WatchJob {#rookery_jobs_v1_watchjob}

struct 132. Following a job.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_jobs_v1_jobid) | The job. |
| 1 | `log` | bool | Also send its log. |
| 2 | `after` | uint, optional | Send log items after this seq. Absent: the whole log. |

### JobEvent {#rookery_jobs_v1_jobevent}

union 133. One event of a job being watched.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `state` | [Job](#rookery_jobs_v1_job) | The job as it is now. The first event, then one each time its state changes. The stream ends after a final state. |
| 1 | `log` | [LogItem](#rookery_jobs_v1_logitem) | A log item. |
| 2 | `progress` | [Progress](#rookery_jobs_v1_progress) | How far it is. |

### LogRequest {#rookery_jobs_v1_logrequest}

struct 134. A part of a job's log.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_jobs_v1_jobid) | The job. |
| 1 | `after` | uint, optional | Items after this seq. |
| 2 | `limit` | uint, optional | At most this many, up to 1000. |

### LogPage {#rookery_jobs_v1_logpage}

struct 135. A part of a job's log.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `items` | list&lt;[LogItem](#rookery_jobs_v1_logitem)> | The items. |
| 1 | `state` | [JobState](#rookery_jobs_v1_jobstate) | The job's state when they were read. |

### Enqueue {#rookery_jobs_v1_enqueue}

struct 136. A job to start.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | Its kind. |
| 1 | `params` | [ValueMap](#rookery_jobs_v1_valuemap) | Its parameters. |
| 2 | `subject` | [Uri](#rookery_jobs_v1_uri), optional | What it works on. |
| 3 | `idempotencyKey` | string, optional | Enqueueing again with the same key gives the first job. |
| 4 | `runAt` | timestamp, optional | Not before this time. |
| 5 | `maxAttempts` | uint, optional | How many attempts it gets. 1 by default. |

### LeaseRequest {#rookery_jobs_v1_leaserequest}

struct 143. A lease to take.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name, in the caller's own namespace. |
| 1 | `holder` | string | Who holds it, for the record. |
| 2 | `ttlMs` | uint | How long it lasts without a renewal. |

### Lease {#rookery_jobs_v1_lease}

struct 144. A held lease.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `holder` | string | Who holds it. |
| 2 | `fence` | uint | Its fence, which goes up each time it is taken. |
| 3 | `expiresAt` | timestamp | When it lapses. |

### LeaseRenew {#rookery_jobs_v1_leaserenew}

struct 145. Extending a lease one holds.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `fence` | uint | The fence it was taken at. |
| 2 | `ttlMs` | uint | How long it lasts from now. |

### LeaseRelease {#rookery_jobs_v1_leaserelease}

struct 146. Giving a lease up.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `fence` | uint | The fence it was taken at. |

### LeaseState {#rookery_jobs_v1_leasestate}

struct 147. Who holds a lease.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `lease` | [Lease](#rookery_jobs_v1_lease), optional | The lease. Absent: free. |
