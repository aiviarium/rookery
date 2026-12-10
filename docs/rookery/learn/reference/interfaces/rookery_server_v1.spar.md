# rookery.server@1 {#rookery_server_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The server itself: the version of the rookery program it runs, the newest release its release source offers, whether it upgrades itself, and upgrading it.

- Version: 1.3.0
- Implemented by: rookery.server on node rookery
- Hash: `01dc241ca2639c06f3877058a2e22746c355203273bcb748af24645d97e63312c6`
- Vectors: vectors/rookery.server@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Server {#rookery_server_v1_service_0_server}

The server itself.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `status` | unit | [ServerInfo](#rookery_server_v1_serverinfo) | use |  | The version the server runs, and what the last release check found. (idempotent) |
| 1 | `checkRelease` | unit | [ServerInfo](#rookery_server_v1_serverinfo) | manage | unavailable | Reads the release source now, and answers what it found. |
| 2 | `setAutoUpgrade` | bool | [ServerInfo](#rookery_server_v1_serverinfo) | manage |  | Turns upgrading the server by itself on or off. |
| 3 | `upgrade` | [UpgradeRequest](#rookery_server_v1_upgraderequest) | [JobRef](#rookery_server_v1_jobref) | manage | invalid_argument, failed_precondition, unavailable | Upgrades the server to a release: fetches it, checks it against the release's SHA256SUMS, replaces the program keeping the one before, restarts the units and rolls back if the new program does not come up healthy. The job streams its log until the server restarts, which ends it; status then answers how the upgrade came out. Hosts follow the server's version as they link. Before it starts, it checks every installed plugin's requires against the release's manifest, and refuses with failed_precondition, naming each blocker, unless force is set. |
| 4 | `backup` | unit | [ServerBackup](#rookery_server_v1_serverbackup) | manage | unavailable | A backup of the server as a byte stream: a consistent copy of Rookery's state, the mesh's CA certificates and the files its sealed values need. It holds secrets: keep it as safely as the offline CA. Admins only. Check it against its sha256. |
| 5 | `problems` | unit | list&lt;[ServerProblem](#rookery_server_v1_serverproblem)> | manage |  | The last warnings and errors rookery serve logged since it started, newest first, at most 200. Admins only. (idempotent) |

## Types {#rookery_server_v1_types}

### Uri {#rookery_server_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### JobId {#rookery_server_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### JobRef {#rookery_server_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_server_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_server_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### ReleaseCheck {#rookery_server_v1_releasecheck}

struct 128. What the last look at the release source found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | string | Where releases come from, such as github.com/aiviarium/rookery. |
| 1 | `latest` | string, optional | The version of the newest release, such as 0.9.0. Absent before the first check, and when the last check failed. |
| 2 | `notes` | string, optional | A link to that release's notes. |
| 3 | `checkedAt` | timestamp, optional | When the source was last read. |
| 4 | `problem` | string, optional | Why the last check failed, when it did. |
| 5 | `newer` | bool | Whether latest is newer than the version the server runs. A version that is not a release, such as dev, is never behind. |
| 6 | `blockers` | list&lt;[ReleaseBlocker](#rookery_server_v1_releaseblocker)>, optional | When latest is newer: what refuses an upgrade to it without force. Checked against the installed plugins whenever the server answers, from the release manifest read when the release was checked. |

### ServerInfo {#rookery_server_v1_serverinfo}

struct 129. The server and what is newer than it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `version` | string | The version of the rookery program the server runs, such as 0.9.0, or dev. |
| 1 | `os` | string | The operating system it runs on, such as linux. |
| 2 | `arch` | string | Its architecture, such as amd64 or arm64. |
| 3 | `release` | [ReleaseCheck](#rookery_server_v1_releasecheck) | The newest release its release source offers. Checked on a schedule, and on request. |
| 4 | `autoUpgrade` | bool | Whether the server upgrades itself to a newer release when it finds one. Off unless an admin turns it on. |
| 5 | `upgrade` | [Upgrade](#rookery_server_v1_upgrade), optional | The last upgrade of the server. Absent when no upgrade ran. |
| 6 | `canUpgrade` | bool, optional | Whether the server has what an upgrade needs: the upgrade unit that the install of this release puts in place. Absent or false on a server installed by an earlier release, until `rookery server install` runs on it once. |

### UpgradeState {#rookery_server_v1_upgradestate}

enum 130. How the last upgrade of the server is. Readers treat values they don't know as failed.

| Sigil | Value | |
|---|---|---|
| 128 | `running` | It is being made ready: the release is fetched and checked. |
| 129 | `restarting` | The new program is in place and the server restarts on it. It rolls back if the new one does not come up. |
| 130 | `done` | The server runs the release. |
| 131 | `rolledBack` | The new program did not come up healthy, and the server runs the one before again. |
| 132 | `failed` | It stopped before anything was replaced, or it could not roll back: the message says what to do. |

### Upgrade {#rookery_server_v1_upgrade}

struct 131. The last upgrade of the server, which goes on across the restart it makes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id, which names it in the upgrade unit's log. |
| 1 | `state` | [UpgradeState](#rookery_server_v1_upgradestate) | How it is. |
| 2 | `from` | string | The version the server ran before. |
| 3 | `to` | string | The version it moved, or tried to move, to. |
| 4 | `at` | timestamp | When the state last changed. |
| 5 | `message` | string, optional | What went wrong, or what happened last. |
| 6 | `job` | [JobId](#rookery_server_v1_jobid), optional | The job that asked for it, when a call did. |

### UpgradeRequest {#rookery_server_v1_upgraderequest}

struct 132. Which release to upgrade to.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `version` | string, optional | A release's version, such as 0.9.1 or v0.9.1. Without one, the newest release, which has to be newer than the version that runs. A version is taken even when it is older: that is how to go back. |
| 1 | `force` | bool, optional | Upgrade even when the release has blockers: installed plugins that would stop working on it, or no manifest to check them against. |

### ServerBackup {#rookery_server_v1_serverbackup}

struct 133. A backup of the server, as a byte stream.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | The archive's name, such as rookery-backup-20260102T150405Z.tar.gz. |
| 1 | `sha256` | bytes | The SHA-256 of the archive. |
| 2 | `size` | uint | Its size in bytes. |
| 3 | `data` | bytes stream | The tar.gz archive: manifest.json, which lists each file with its SHA-256 and what the archive leaves out, and the files. |

### ReleaseBlocker {#rookery_server_v1_releaseblocker}

struct 134. Why an upgrade to a release would be refused without force: an installed plugin that would stop working on it, or a release whose manifest is missing, so nothing can be checked.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `message` | string | What would break and what to do, in a sentence for people. |
| 1 | `plugin` | string, optional | The installed plugin's id. Absent when the release's manifest is missing. |
| 2 | `version` | string, optional | The installed plugin's version. |

### ServerProblem {#rookery_server_v1_serverproblem}

struct 135. A warning or error rookery serve logged.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `at` | timestamp | When it was logged. |
| 1 | `level` | string | warn or error. |
| 2 | `message` | string | What it logged. |
| 3 | `attrs` | map&lt;string, string> | Its attributes, such as host or err. Those whose name says they may hold a secret, such as token, password or key, read &#91;redacted&#93;. |
