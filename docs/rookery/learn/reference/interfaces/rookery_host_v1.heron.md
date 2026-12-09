# rookery.host@1 {#rookery_host_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The host controller: status, updates and power, sessions as byte streams, files, units, logs, processes, applying a bundle, the host's mesh configuration, port forwards, endpoint dialing, and Compose projects and volumes on its Docker engine. Methods at use act as the agent account; methods at manage act as root or change the host. Sessions of the agent account are shared; those of other accounts are their opener's. Lasting terminals run programs and coding agents that outlive rookeryd.

- Version: 1.12.0
- Implemented by: host.&lt;id>, published by rookeryd on every managed host
- Hash: `01a4dde45b65a5e3fe5558eeb91e2b9b7e777f815afc96b90ef5b04141913c223d`
- Vectors: vectors/rookery.host@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Host {#rookery_host_v1_service_0_host}

The host itself.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `status` | unit | [HostStatus](#rookery_host_v1_hoststatus) | use |  | Who the host is, what runs on it and what was applied, without measuring anything. (idempotent) |
| 1 | `stats` | unit | [Stats](#rookery_host_v1_stats) | use |  | Load, CPU, memory, filesystems, network, GPUs and unit states, read now. (idempotent) |
| 2 | `power` | [PowerRequest](#rookery_host_v1_powerrequest) | unit | manage | failed_precondition | Reboots the host, powers it off or suspends it. Refused while sessions run, unless forced. |
| 4 | `update` | unit | [Session](#rookery_host_v1_session) | manage | resource_exhausted, failed_precondition | Upgrades the system's packages with apt, as root, in a session the caller owns. It goes on if the caller leaves. |
| 5 | `updateRookeryd` | [RookerydUpdate](#rookery_host_v1_rookerydupdate) | [RookerydUpdated](#rookery_host_v1_rookerydupdated) | manage | failed_precondition, unavailable, data_loss | Replaces rookeryd with the server's build for the host's system: fetches it from rookery.release, checks its SHA-256, puts it in place of the program in one rename and restarts rookeryd through systemd once the call is answered. Nothing changes when the build that runs is the server's, unless forced. |

## Service 2: Sessions {#rookery_host_v1_service_2_sessions}

Terminals and processes. Sessions of the agent account are shared with everyone who may use the host; those of other accounts are their opener's and of those who adopted them.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 20 | `list` | unit | list&lt;[Session](#rookery_host_v1_session)> | use |  | The sessions the caller may use, running and ended: every session of the agent account, and those of other accounts the caller opened or adopted. (idempotent) |
| 21 | `listAll` | unit | list&lt;[Session](#rookery_host_v1_session)> | manage |  | Every session on the host. (idempotent) |
| 22 | `open` | [OpenSession](#rookery_host_v1_opensession) | [Session](#rookery_host_v1_session) | use | invalid_argument, resource_exhausted, failed_precondition | Opens a terminal or a process as the agent account. |
| 23 | `openPrivileged` | [OpenSessionAs](#rookery_host_v1_opensessionas) | [Session](#rookery_host_v1_session) | manage | invalid_argument, not_found, resource_exhausted, failed_precondition | Opens a terminal or a process as another account, such as root. |
| 24 | `get` | [SessionId](#rookery_host_v1_sessionid) | [Session](#rookery_host_v1_session) | use | not_found | One session. (idempotent) |
| 25 | `attach` | [AttachRequest](#rookery_host_v1_attachrequest) | [Attached](#rookery_host_v1_attached) | use | not_found, failed_precondition | Joins a session: its output as a byte stream, live, and the caller's input as another. |
| 26 | `output` | [OutputRequest](#rookery_host_v1_outputrequest) | [Output](#rookery_host_v1_output) | use | not_found, out_of_range | A part of what a session wrote, by bytes or by its last lines. (idempotent) |
| 27 | `screen` | [ScreenRequest](#rookery_host_v1_screenrequest) | [Screen](#rookery_host_v1_screen) | use | not_found, failed_precondition | A terminal's screen as text. (idempotent) |
| 28 | `write` | [WriteRequest](#rookery_host_v1_writerequest) | unit | use | not_found, failed_precondition | Types into a terminal or writes to a process's input, without attaching. |
| 29 | `resize` | [ResizeRequest](#rookery_host_v1_resizerequest) | unit | use | not_found, failed_precondition | Gives a terminal a new size. (idempotent) |
| 30 | `signal` | [SignalRequest](#rookery_host_v1_signalrequest) | unit | use | not_found, failed_precondition | Sends a signal to a session's process group. |
| 31 | `close` | [SessionId](#rookery_host_v1_sessionid) | unit | use |  | Ends a session (HUP, then TERM and KILL for a terminal, KILL after 5 seconds for a process) and forgets it with its output. (idempotent) |
| 32 | `adopt` | [SessionId](#rookery_host_v1_sessionid) | [Session](#rookery_host_v1_session) | manage | not_found | Makes the caller a participant of a session of another account, such as root's or an action's. Sessions of the agent account need none. |
| 33 | `exec` | [ExecRequest](#rookery_host_v1_execrequest) | [ExecResult](#rookery_host_v1_execresult) | use | invalid_argument, failed_precondition | Runs a command to its end as the agent account and answers its output. |
| 34 | `execPrivileged` | [ExecAs](#rookery_host_v1_execas) | [ExecResult](#rookery_host_v1_execresult) | manage | invalid_argument, not_found, failed_precondition | Runs a command to its end as another account, such as root. |
| 35 | `watch` | unit | stream&lt;[SessionEvent](#rookery_host_v1_sessionevent)> | use |  | The sessions the caller may use, then each change as it happens, until the caller ends the call. |
| 36 | `watchOnly` | [WatchSessions](#rookery_host_v1_watchsessions) | stream&lt;[SessionEvent](#rookery_host_v1_sessionevent)> | use | invalid_argument | Like watch, for the sessions the caller names: the snapshot and the changes of those alone, until the caller ends the call. |

## Service 3: Files {#rookery_host_v1_service_3_files}

Files inside the host's roots: as the agent account, or with the methods ending in As, at manage, as another account such as root.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 40 | `stat` | string | [FileInfo](#rookery_host_v1_fileinfo)? | use | permission_denied | What a path is, or nothing when nothing is there. (idempotent) |
| 41 | `list` | [ListRequest](#rookery_host_v1_listrequest) | [Listing](#rookery_host_v1_listing) | use | not_found, permission_denied, failed_precondition | A page of what a folder holds. (idempotent) |
| 42 | `read` | [ReadRequest](#rookery_host_v1_readrequest) | [FileData](#rookery_host_v1_filedata) | use | not_found, permission_denied, failed_precondition, out_of_range | A file's content as a byte stream. (idempotent) |
| 43 | `write` | [WriteFile](#rookery_host_v1_writefile) | [FileInfo](#rookery_host_v1_fileinfo) | use | already_exists, permission_denied, failed_precondition, aborted | Writes a file from a byte stream. |
| 44 | `remove` | [RemoveRequest](#rookery_host_v1_removerequest) | unit | use | permission_denied, failed_precondition | Removes a file, or a folder with recursive. Nothing there is no error. (idempotent) |
| 94 | `accounts` | unit | list&lt;[LocalAccount](#rookery_host_v1_localaccount)> | manage |  | The accounts the file methods may act as, with their roots: root, the agent, the operator and the people's accounts. (idempotent) |
| 95 | `statAs` | [StatAs](#rookery_host_v1_statas) | [FileInfo](#rookery_host_v1_fileinfo)? | manage | invalid_argument, permission_denied, failed_precondition | What a path is, as an account. (idempotent) |
| 96 | `listAs` | [ListAs](#rookery_host_v1_listas) | [Listing](#rookery_host_v1_listing) | manage | invalid_argument, not_found, permission_denied, failed_precondition | A page of what a folder holds, as an account. (idempotent) |
| 97 | `readAs` | [ReadAs](#rookery_host_v1_readas) | [FileData](#rookery_host_v1_filedata) | manage | invalid_argument, not_found, permission_denied, failed_precondition, out_of_range | A file's content as a byte stream, as an account. (idempotent) |
| 98 | `writeAs` | [WriteAs](#rookery_host_v1_writeas) | [FileInfo](#rookery_host_v1_fileinfo) | manage | invalid_argument, already_exists, permission_denied, failed_precondition, aborted | Writes a file from a byte stream as an account, which owns what it makes. |
| 99 | `removeAs` | [RemoveAs](#rookery_host_v1_removeas) | unit | manage | invalid_argument, permission_denied, failed_precondition | Removes a file, or a folder with recursive, as an account. Nothing there is no error. (idempotent) |
| 428 | `rename` | [RenameRequest](#rookery_host_v1_renamerequest) | [FileInfo](#rookery_host_v1_fileinfo) | use | not_found, already_exists, permission_denied, failed_precondition | Renames a file or folder, a link itself, atomically within one root. Refused while anything is at the new path. Missing folders are not made. |
| 429 | `renameAs` | [RenameAs](#rookery_host_v1_renameas) | [FileInfo](#rookery_host_v1_fileinfo) | manage | invalid_argument, not_found, already_exists, permission_denied, failed_precondition | Renames a file or folder as an account, as rename does. |

## Service 4: Units {#rookery_host_v1_service_4_units}

The host's systemd units.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 50 | `list` | unit | list&lt;[SystemUnit](#rookery_host_v1_systemunit)> | use |  | The units and their state. (idempotent) |
| 51 | `get` | string | [UnitDetail](#rookery_host_v1_unitdetail) | use | not_found | One unit with its properties. (idempotent) |
| 52 | `act` | [UnitAction](#rookery_host_v1_unitaction) | unit | manage | not_found, failed_precondition | Starts, stops, restarts, reloads, enables or disables a unit. |

## Service 5: Logs {#rookery_host_v1_service_5_logs}

The host's journal.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 55 | `read` | [LogQuery](#rookery_host_v1_logquery) | [JournalPage](#rookery_host_v1_journalpage) | manage | invalid_argument | Journal entries, oldest first. (idempotent) |
| 56 | `follow` | [LogQuery](#rookery_host_v1_logquery) | stream&lt;[JournalEntry](#rookery_host_v1_journalentry)> | manage | invalid_argument | Journal entries, then each one as it is logged, until the caller ends the call. |

## Service 6: Processes {#rookery_host_v1_service_6_processes}

The host's processes.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 60 | `list` | unit | list&lt;[Process](#rookery_host_v1_process)> | use |  | The processes, from /proc. (idempotent) |
| 61 | `signal` | [ProcessSignal](#rookery_host_v1_processsignal) | unit | manage | not_found | Sends a signal to a process. |

## Service 9: Apply {#rookery_host_v1_service_9_apply}

Applying the host's profile with Ansible, locally.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 75 | `apply` | [ApplyRequest](#rookery_host_v1_applyrequest) | stream&lt;[ApplyEvent](#rookery_host_v1_applyevent)> | manage | invalid_argument, failed_precondition, data_loss | Unpacks a bundle, runs it with ansible-playbook on the host and streams its output. Cancelling the call stops it. |

## Service 10: Mesh {#rookery_host_v1_service_10_mesh}

The host's Nebula: its certificate, its CAs, its blocklist and its firewall.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 80 | `status` | unit | [MeshStatus](#rookery_host_v1_meshstatus) | use |  | The host's overlay address, groups, certificate and configuration. (idempotent) |
| 81 | `configure` | [MeshConfig](#rookery_host_v1_meshconfig) | unit | manage | invalid_argument, aborted | Applies a mesh configuration, which reverts by itself unless it is confirmed in time. |
| 82 | `confirm` | uint | unit | manage | not_found | Confirms a pending configuration, from a new session, so it stays. (idempotent) |
| 83 | `renew` | unit | [Renewed](#rookery_host_v1_renewed) | manage | unavailable | Makes a new key pair now and gets a certificate for it from rookery.mesh. |

## Service 12: Network {#rookery_host_v1_service_12_network}

Port forwards and endpoint dialing, as byte streams.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 90 | `listeners` | unit | list&lt;[Listener](#rookery_host_v1_listener)> | use |  | The sockets listening on the host, to forward ports to. (idempotent) |
| 91 | `connect` | [PortConnect](#rookery_host_v1_portconnect) | bytes stream | use | invalid_argument, permission_denied, unavailable | A TCP connection to a port on the host's loopback that a feature of the last good apply declares (Network.ports). The port is dialed before the first byte. |
| 92 | `dial` | [EndpointDial](#rookery_host_v1_endpointdial) | bytes stream | manage | invalid_argument, permission_denied, unavailable | A TCP connection to an address on the host's own networks, for Rookery to reach the endpoints of resources. |
| 93 | `ports` | unit | list&lt;[ForwardPort](#rookery_host_v1_forwardport)> | use |  | The ports Network.connect reaches: those the applied features declare. (idempotent) |

## Service 13: Lsp {#rookery_host_v1_service_13_lsp}

Language servers for the code editor, run as the agent account next to the files.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 100 | `servers` | unit | list&lt;[LspServer](#rookery_host_v1_lspserver)> | use |  | The servers the host offers: the built-in gopls, typescript-language-server and rust-analyzer, and those declared in /etc/rookery/lsp.d/*.json, with whether each is installed. (idempotent) |
| 101 | `connect` | [LspConnect](#rookery_host_v1_lspconnect) | bytes stream | use | invalid_argument, not_found, resource_exhausted, unavailable | Starts a server in a workspace as the agent account and relays its stdin and stdout, which carry LSP frames unchanged, as byte streams. The server ends when the call does. |

## Service 40: Docker {#rookery_host_v1_service_40_docker}

Compose projects and volumes on the host's Docker engine, for rookery.services. Needs docker/engine applied.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 400 | `deploy` | [ComposeDeploy](#rookery_host_v1_composedeploy) | stream&lt;[LogItem](#rookery_host_v1_logitem)> | manage | invalid_argument, failed_precondition | Writes a project's folder (mode 0700, files 0600 unless they say) and runs docker compose up -d --remove-orphans, streaming its output. |
| 401 | `act` | [ComposeAction](#rookery_host_v1_composeaction) | stream&lt;[LogItem](#rookery_host_v1_logitem)> | manage | invalid_argument, not_found, failed_precondition | Starts, stops, restarts or takes down a project, streaming the output. |
| 402 | `status` | string | [ProjectStatus](#rookery_host_v1_projectstatus) | use | invalid_argument, failed_precondition | A project's containers, with their state and health. (idempotent) |
| 403 | `logs` | [ComposeLogs](#rookery_host_v1_composelogs) | stream&lt;[LogItem](#rookery_host_v1_logitem)> | use | invalid_argument, not_found, failed_precondition | A project's container logs, oldest first, then new lines with follow. Each item's fields hold its container's name under container. |
| 404 | `projects` | unit | list&lt;[ProjectStatus](#rookery_host_v1_projectstatus)> | use | failed_precondition | Every project on the host. (idempotent) |
| 405 | `volumes` | [VolumeQuery](#rookery_host_v1_volumequery) | list&lt;[DockerVolume](#rookery_host_v1_dockervolume)> | use | failed_precondition | The volumes on the engine. (idempotent) |
| 406 | `volume` | string | [DockerVolume](#rookery_host_v1_dockervolume) | use | not_found, failed_precondition | One volume, measured. (idempotent) |
| 407 | `createVolume` | [VolumeCreate](#rookery_host_v1_volumecreate) | [DockerVolume](#rookery_host_v1_dockervolume) | manage | invalid_argument, already_exists, failed_precondition | Makes a local volume labelled as Rookery's, and gives it its owner. |
| 408 | `removeVolume` | string | unit | manage | not_found, failed_precondition | Removes a volume. Refused while a container mounts it. |

## Service 41: Terminals {#rookery_host_v1_service_41_terminals}

Terminals beyond a session's methods: programs in terminals that outlive rookeryd and the callers that attach to them. The per-terminal methods follow Sessions' rules of who may use what.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 409 | `status` | unit | [TerminalsStatus](#rookery_host_v1_terminalsstatus) | use |  | The terminal holder of the agent's terminals, started when it does not run. (idempotent) |
| 410 | `templates` | unit | list&lt;[TerminalTemplate](#rookery_host_v1_terminaltemplate)> | use | unavailable | The templates terminals can be started as. (idempotent) |
| 411 | `run` | [TerminalRun](#rookery_host_v1_terminalrun) | [Session](#rookery_host_v1_session) | use | invalid_argument, resource_exhausted, failed_precondition, unavailable | Starts a program or a template with its task in a terminal as the agent account. |
| 412 | `send` | [TerminalSend](#rookery_host_v1_terminalsend) | [TerminalTurn](#rookery_host_v1_terminalturn) | use | invalid_argument, not_found, failed_precondition, unavailable | Pastes text into a terminal and presses Enter, once a person typing there has paused, and can wait for the turn it starts. |
| 413 | `keys` | [TerminalKeys](#rookery_host_v1_terminalkeys) | [TerminalTurn](#rookery_host_v1_terminalturn) | use | invalid_argument, not_found, failed_precondition, unavailable | Presses named keys in a terminal, encoded for the program's keyboard modes. |
| 414 | `wait` | [TerminalWait](#rookery_host_v1_terminalwait) | [TerminalWaited](#rookery_host_v1_terminalwaited) | use | not_found, unavailable | Waits until a terminal's program goes quiet, prints a text, or ends. (idempotent) |
| 415 | `interrupt` | [TerminalInterrupt](#rookery_host_v1_terminalinterrupt) | [TerminalInterrupted](#rookery_host_v1_terminalinterrupted) | use | not_found, failed_precondition, unavailable | Presses the stop key in a terminal and tells what happened. It never escalates. |
| 416 | `put` | [TerminalPut](#rookery_host_v1_terminalput) | [TerminalPlaced](#rookery_host_v1_terminalplaced) | use | invalid_argument, not_found, failed_precondition, unavailable | Puts a file beside a terminal, on its host, for its program to read. It types nothing. |
| 417 | `label` | [TerminalLabels](#rookery_host_v1_terminallabels) | [Session](#rookery_host_v1_session) | use | invalid_argument, not_found, unavailable | Sets or removes a terminal's labels. (idempotent) |
| 418 | `keep` | [TerminalKeep](#rookery_host_v1_terminalkeep) | [Session](#rookery_host_v1_session) | use | not_found, failed_precondition, unavailable | Sets whether a terminal replaces a lost program with a shell. (idempotent) |
| 419 | `kill` | [SessionId](#rookery_host_v1_sessionid) | [Session](#rookery_host_v1_session) | use | not_found, unavailable | Ends a terminal's program (HUP, TERM, then KILL) and keeps the terminal, finished, with its screen and history. Sessions.close removes it. |

## Types {#rookery_host_v1_types}

### Principal {#rookery_host_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_host_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_host_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Labels {#rookery_host_v1_labels}

alias 67. Free key-value labels.

Encoded as map&lt;string, string>.

### HostId {#rookery_host_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### Level {#rookery_host_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### Value {#rookery_host_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_host_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_host_v1_valuemap) | Values by name. |

### ValueMap {#rookery_host_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_host_v1_value)>.

### Problem {#rookery_host_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_host_v1_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_host_v1_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_host_v1_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_host_v1_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_host_v1_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_host_v1_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_host_v1_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_host_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_host_v1_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_host_v1_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_host_v1_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_host_v1_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_host_v1_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_host_v1_level) | The level it needs. |

### Retry {#rookery_host_v1_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_host_v1_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_host_v1_errordetail), optional | Typed details. |

### LogLevel {#rookery_host_v1_loglevel}

enum 89. How much a log item matters.

| Sigil | Value | |
|---|---|---|
| 67 | `debug` | Detail for debugging. |
| 68 | `info` | Normal progress. |
| 69 | `warn` | Something to look at. |
| 70 | `error` | Something failed. |

### LogItem {#rookery_host_v1_logitem}

struct 90. One item of a log: a job's, an apply's, a provisioner's.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `seq` | uint | Its position in the log, from 1. Pass it as after to read on from it. |
| 1 | `at` | timestamp | When it was written. |
| 2 | `level` | [LogLevel](#rookery_host_v1_loglevel) | How much it matters. |
| 3 | `text` | string | The line, without its newline. |
| 4 | `fields` | [ValueMap](#rookery_host_v1_valuemap), optional | Structured data that goes with it, such as the task of an apply. |

### Protocol {#rookery_host_v1_protocol}

enum 92. A transport protocol.

| Sigil | Value | |
|---|---|---|
| 71 | `tcp` | TCP. |
| 72 | `udp` | UDP. |

### TermSize {#rookery_host_v1_termsize}

struct 128. A terminal's size.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `cols` | uint | Columns. |
| 1 | `rows` | uint | Rows. |

### OsInfo {#rookery_host_v1_osinfo}

struct 129. The host's system.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | The distribution, such as ubuntu. |
| 1 | `version` | string | Its version, such as 26.04. |
| 2 | `arch` | string | The architecture, such as amd64. |
| 3 | `kernel` | string | The kernel release. |

### Applied {#rookery_host_v1_applied}

struct 130. What the last apply left on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | The profile revision it applied. |
| 1 | `sha256` | bytes | The SHA-256 of the bundle. |
| 2 | `at` | timestamp | When it ended. |
| 3 | `ok` | bool | Whether it succeeded. |

### FileRoot {#rookery_host_v1_fileroot}

struct 131. A folder the file methods may reach.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path. |
| 1 | `writable` | bool | Whether files in it can be written. |
| 2 | `label` | string, optional | What it is, for people, such as the agent's home or a mount's filesystem. |

### HostStatus {#rookery_host_v1_hoststatus}

struct 132. Who the host is and what it runs, read cheaply.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_host_v1_hostid) | The host's id. |
| 1 | `hostname` | string | Its hostname. |
| 2 | `version` | string | The version of rookeryd. |
| 3 | `os` | [OsInfo](#rookery_host_v1_osinfo) | Its system. |
| 4 | `bootedAt` | timestamp | When it booted. |
| 5 | `type` | [HostType](#rookery_host_v1_hosttype) | What it was applied as. |
| 6 | `features` | list&lt;string> | The plugin features applied, as plugin/feature. |
| 7 | `applied` | [Applied](#rookery_host_v1_applied), optional | The last apply. Absent before the first. |
| 8 | `roots` | list&lt;[FileRoot](#rookery_host_v1_fileroot)> | Where the file methods may go. |
| 9 | `sessions` | uint | How many sessions are running. |
| 10 | `build` | bytes, optional | The SHA-256 of the rookery program rookeryd runs from, which tells builds of one version apart. |

### Memory {#rookery_host_v1_memory}

struct 133. Memory in bytes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `total` | uint | In all. |
| 1 | `used` | uint | In use. |
| 2 | `available` | uint | Available to programs. |

### Filesystem {#rookery_host_v1_filesystem}

struct 134. A mounted filesystem, in bytes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `mount` | string | Where it is mounted. |
| 1 | `fstype` | string | Its type, such as ext4. |
| 2 | `total` | uint | Its size. |
| 3 | `used` | uint | Used. |
| 4 | `available` | uint | Available. |

### NetInterface {#rookery_host_v1_netinterface}

struct 135. A network interface.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name, such as eth0 or nebula1. |
| 1 | `addresses` | list&lt;string> | Its addresses, with prefix length. |
| 2 | `rxBytes` | uint | Bytes received since boot. |
| 3 | `txBytes` | uint | Bytes sent since boot. |

### Gpu {#rookery_host_v1_gpu}

struct 136. A GPU.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its model. |
| 1 | `memoryTotal` | uint | Its memory in bytes. |
| 2 | `memoryUsed` | uint | Memory in use. |
| 3 | `utilization` | float64 | Its load, from 0 to 1. |

### UnitCounts {#rookery_host_v1_unitcounts}

struct 137. How many systemd units are in each state.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `active` | uint | Active. |
| 1 | `failed` | uint | Failed. |
| 2 | `inactive` | uint | Inactive. |

### Stats {#rookery_host_v1_stats}

struct 138. The host's load, measured now.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `at` | timestamp | When it was read. |
| 1 | `load` | list&lt;float64> | The load averages over 1, 5 and 15 minutes. |
| 2 | `cpus` | uint | Logical CPUs. |
| 3 | `cpu` | float64 | CPU use since the last read, from 0 to 1. |
| 4 | `memory` | [Memory](#rookery_host_v1_memory) | Memory. |
| 5 | `swap` | [Memory](#rookery_host_v1_memory) | Swap. |
| 6 | `filesystems` | list&lt;[Filesystem](#rookery_host_v1_filesystem)> | Mounted filesystems. |
| 7 | `network` | list&lt;[NetInterface](#rookery_host_v1_netinterface)> | Network interfaces. |
| 8 | `gpus` | list&lt;[Gpu](#rookery_host_v1_gpu)> | GPUs. |
| 9 | `units` | [UnitCounts](#rookery_host_v1_unitcounts) | Unit states. |
| 10 | `uptimeMs` | uint | Milliseconds since boot. |

### PowerVerb {#rookery_host_v1_powerverb}

enum 139. What to do with the host's power.

| Sigil | Value | |
|---|---|---|
| 128 | `reboot` | Restart it. |
| 129 | `poweroff` | Turn it off. |
| 130 | `suspend` | Suspend it. |

### PowerRequest {#rookery_host_v1_powerrequest}

struct 140. A power change.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `verb` | [PowerVerb](#rookery_host_v1_powerverb) | What to do. |
| 1 | `force` | bool | Do it although sessions run. |

### SessionId {#rookery_host_v1_sessionid}

alias 143. A session's id on its host.

Encoded as uuid.

### SessionKind {#rookery_host_v1_sessionkind}

enum 144. What a session runs.

| Sigil | Value | |
|---|---|---|
| 131 | `terminal` | A program on a pseudo-terminal, kept with its screen. It outlives rookeryd. |
| 132 | `process` | A program with piped standard input, output and error. It ends with rookeryd. |

### SessionState {#rookery_host_v1_sessionstate}

enum 145. Whether a session runs.

| Sigil | Value | |
|---|---|---|
| 133 | `running` | It runs. |
| 134 | `exited` | Its program ended. Its output is kept until it is closed. |

### Session {#rookery_host_v1_session}

struct 146. A terminal or a process on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [SessionId](#rookery_host_v1_sessionid) | Its id. |
| 1 | `kind` | [SessionKind](#rookery_host_v1_sessionkind) | What it runs. |
| 2 | `title` | string, optional | Its title. |
| 3 | `command` | list&lt;string> | The program and its arguments. |
| 4 | `cwd` | string, optional | The folder it started in. |
| 5 | `account` | string | The account it runs as. |
| 6 | `owner` | [Principal](#rookery_host_v1_principal) | Who opened it. |
| 7 | `participants` | list&lt;[Principal](#rookery_host_v1_principal)> | Its owner and those who adopted it. Anyone with use on the host may use a session of the agent account. |
| 8 | `action` | string, optional | The method that started it, such as Host.update. |
| 9 | `state` | [SessionState](#rookery_host_v1_sessionstate) | Whether it runs. |
| 10 | `exitCode` | int, optional | How its program ended, once it has. |
| 11 | `startedAt` | timestamp | When it started. |
| 12 | `endedAt` | timestamp, optional | When its program ended. |
| 13 | `size` | [TermSize](#rookery_host_v1_termsize), optional | A terminal's size. |
| 14 | `outputBytes` | uint | How many bytes it has written. An offset for attach and output: a terminal keeps its last 2 MiB, a process 16 MiB. |
| 15 | `lasting` | bool, optional | Whether it outlives rookeryd: set on terminals, which the account's terminal holder keeps. The Terminals methods work on these. |
| 16 | `labels` | map&lt;string, string>, optional | Labels of a terminal, key=value, for people and programs. |
| 17 | `agent` | [TerminalAgent](#rookery_host_v1_terminalagent), optional | What the program in the terminal reports about its work. Absent when it reports nothing. |
| 18 | `template` | string, optional | The template a terminal was started from. |
| 19 | `keep` | bool, optional | Whether a terminal replaces a lost program with a shell. |

### OpenSession {#rookery_host_v1_opensession}

struct 147. A session to open.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | [SessionKind](#rookery_host_v1_sessionkind) | A terminal or a process. |
| 1 | `command` | list&lt;string> | The program and its arguments. Empty for the account's login shell. |
| 2 | `cwd` | string, optional | The folder to start in. The account's home by default. |
| 3 | `env` | map&lt;string, string> | Variables to add to its environment. |
| 4 | `title` | string, optional | A title. |
| 5 | `size` | [TermSize](#rookery_host_v1_termsize), optional | A terminal's size. |
| 6 | `timeoutMs` | uint, optional | End it after this long. |
| 7 | `input` | bytes, optional | Standard input to write first, for a process. |

### OpenSessionAs {#rookery_host_v1_opensessionas}

struct 148. A session to open as another account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account, such as root or the operator. |
| 1 | `session` | [OpenSession](#rookery_host_v1_opensession) | The session. |

### AttachRequest {#rookery_host_v1_attachrequest}

struct 149. Joining a session.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `from` | uint, optional | Output from this byte offset, or the oldest kept. Absent: a terminal's current screen drawn with its modes and scrollback, then its output; a process's output from its start. |
| 2 | `readOnly` | bool | Only watch; send no input. |
| 3 | `input` | bytes stream | What the caller types, until it ends the call. Empty when read-only. |
| 4 | `size` | [TermSize](#rookery_host_v1_termsize), optional | The viewer's size, which the terminal takes. Absent: the terminal keeps its size. |
| 5 | `control` | bytes stream, optional | What a terminal's viewer reports besides typing, as frames of one byte kind, a 16-bit little-endian length and the payload: 1 resize (cols and rows, 16-bit little endian each), 2 focus (one byte, 1 or 0; the viewer's emulator reports focus to the program itself), 3 replies its emulator made to the program's queries, which do not count as typing. While a viewer that types is attached, its emulator answers the program's queries; with none, the host's does. |

### Attached {#rookery_host_v1_attached}

struct 150. A session joined.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [Session](#rookery_host_v1_session) | The session as it is now. |
| 1 | `offset` | uint | The output offset the stream starts at. |
| 2 | `output` | bytes stream | What the session writes, until its program ends or the caller leaves. A viewer that falls more than 1 MiB behind gets the terminal reset (ESC c) and drawn again instead of what it missed. |

### OutputStream {#rookery_host_v1_outputstream}

enum 151. Which output of a process.

| Sigil | Value | |
|---|---|---|
| 135 | `merged` | Standard output and error as they came. |
| 136 | `stdout` | Standard output. |
| 137 | `stderr` | Standard error. |

### OutputRequest {#rookery_host_v1_outputrequest}

struct 152. A part of a session's output.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `stream` | [OutputStream](#rookery_host_v1_outputstream), optional | For a process. merged by default. |
| 2 | `from` | uint, optional | From this byte offset. |
| 3 | `limit` | uint, optional | At most this many bytes. |
| 4 | `tailLines` | uint, optional | Only the last lines, instead of from. |

### Output {#rookery_host_v1_output}

struct 153. A part of a session's output.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `data` | bytes | The bytes. |
| 1 | `from` | uint | The offset of the first byte. |
| 2 | `next` | uint | The offset after the last byte. |
| 3 | `ended` | bool | Whether the program ended and nothing more will come. |

### ScreenRequest {#rookery_host_v1_screenrequest}

struct 154. A terminal's screen.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `ansi` | bool | Keep colours and attributes as escape sequences. |
| 2 | `history` | uint, optional | Also this many lines of scrollback, above the screen's lines. A terminal keeps 5000. |

### Screen {#rookery_host_v1_screen}

struct 155. A terminal as it looks now.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `lines` | list&lt;string> | Its lines, top first. |
| 1 | `cursorRow` | uint | The cursor's row, from 0. |
| 2 | `cursorCol` | uint | The cursor's column, from 0. |
| 3 | `size` | [TermSize](#rookery_host_v1_termsize) | Its size. |
| 4 | `offset` | uint | The output offset it shows. |

### ResizeRequest {#rookery_host_v1_resizerequest}

struct 156. A new terminal size.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `size` | [TermSize](#rookery_host_v1_termsize) | Its size. |

### Signal {#rookery_host_v1_signal}

enum 157. A signal to send. Readers refuse values they don't know.

| Sigil | Value | |
|---|---|---|
| 138 | `int` | SIGINT. |
| 139 | `term` | SIGTERM. |
| 140 | `hup` | SIGHUP. |
| 141 | `kill` | SIGKILL. |
| 142 | `quit` | SIGQUIT. |
| 143 | `usr1` | SIGUSR1. |
| 144 | `usr2` | SIGUSR2. |

### SignalRequest {#rookery_host_v1_signalrequest}

struct 158. A signal for a session's process group.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `signal` | [Signal](#rookery_host_v1_signal) | The signal. |

### WriteRequest {#rookery_host_v1_writerequest}

struct 159. Input for a session, without attaching.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The session. |
| 1 | `data` | bytes | What to type or write. It is never recorded. |

### ExecRequest {#rookery_host_v1_execrequest}

struct 160. A command to run to its end.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `command` | list&lt;string> | The program and its arguments, never one line for a shell. |
| 1 | `cwd` | string, optional | The folder to run in. |
| 2 | `env` | map&lt;string, string> | Variables to add. |
| 3 | `stdin` | bytes, optional | Its standard input. |
| 4 | `timeoutMs` | uint, optional | At most this long. 60 seconds by default, an hour at most. |

### ExecAs {#rookery_host_v1_execas}

struct 161. A command to run as another account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account, such as root. |
| 1 | `exec` | [ExecRequest](#rookery_host_v1_execrequest) | The command. |

### ExecResult {#rookery_host_v1_execresult}

struct 162. How a command ended.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `exitCode` | int | Its exit status; -1 when a signal ended it. |
| 1 | `stdout` | bytes | Its standard output, cut to what one message holds. |
| 2 | `stderr` | bytes | Its standard error, likewise. |
| 3 | `truncated` | bool | Whether output was cut. |
| 4 | `timedOut` | bool | Whether its timeout ended it. |

### FileKind {#rookery_host_v1_filekind}

enum 163. What a path is.

| Sigil | Value | |
|---|---|---|
| 145 | `file` | A regular file. |
| 146 | `directory` | A folder. |
| 147 | `symlink` | A symbolic link. |
| 148 | `other` | Anything else, such as a socket. |

### FileInfo {#rookery_host_v1_fileinfo}

struct 164. What a path is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path. |
| 1 | `kind` | [FileKind](#rookery_host_v1_filekind) | What it is. |
| 2 | `size` | uint | Its size in bytes. |
| 3 | `mode` | uint | Its permission bits. |
| 4 | `modifiedAt` | timestamp | When it last changed. |
| 5 | `target` | string, optional | Where a symbolic link points. |

### ListRequest {#rookery_host_v1_listrequest}

struct 165. A folder to list.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path, inside a root. |
| 1 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 2 | `after` | [Cursor](#rookery_host_v1_cursor), optional | Go on after this position, from next of the previous page. |

### Listing {#rookery_host_v1_listing}

struct 166. A page of a folder's entries, by name.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | The folder. |
| 1 | `entries` | list&lt;[FileInfo](#rookery_host_v1_fileinfo)> | Its entries. |
| 2 | `next` | [Cursor](#rookery_host_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### ReadRequest {#rookery_host_v1_readrequest}

struct 167. A file to read.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path, inside a root. |
| 1 | `offset` | uint, optional | From this byte. |
| 2 | `length` | uint, optional | At most this many bytes. |

### FileData {#rookery_host_v1_filedata}

struct 168. A file's content.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `info` | [FileInfo](#rookery_host_v1_fileinfo) | The file. |
| 1 | `sha256` | bytes | The SHA-256 of the whole file, for ifMatch. |
| 2 | `data` | bytes stream | The bytes asked for. |

### WriteFile {#rookery_host_v1_writefile}

struct 169. A file to write.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path, inside a writable root. Missing folders are made. |
| 1 | `data` | bytes stream | Its new content. |
| 2 | `ifMatch` | bytes, optional | Write only while the file's SHA-256 is this. Empty: only if it does not exist. |
| 3 | `overwrite` | bool | Replace a file that exists. Implied by ifMatch. |
| 4 | `mode` | uint, optional | Its permission bits. 0644 by default. |

### RemoveRequest {#rookery_host_v1_removerequest}

struct 170. A path to remove.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its absolute path, inside a writable root, never a root itself. |
| 1 | `recursive` | bool | Also a folder with what it holds. |

### SystemUnit {#rookery_host_v1_systemunit}

struct 171. A systemd unit and its state.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name, such as ssh.service. |
| 1 | `description` | string | Its description. |
| 2 | `load` | string | Its load state, such as loaded. |
| 3 | `active` | string | Its active state, such as active or failed. |
| 4 | `sub` | string | Its sub-state, such as running. |
| 5 | `enabled` | string, optional | Its unit file state, such as enabled. |

### UnitDetail {#rookery_host_v1_unitdetail}

struct 172. A unit with all its properties.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `unit` | [SystemUnit](#rookery_host_v1_systemunit) | The unit. |
| 1 | `properties` | map&lt;string, string> | Its properties, as systemctl show gives them. |

### UnitVerb {#rookery_host_v1_unitverb}

enum 173. What to do to a unit.

| Sigil | Value | |
|---|---|---|
| 149 | `start` | Start it. |
| 150 | `stop` | Stop it. |
| 151 | `restart` | Restart it. |
| 152 | `reload` | Reload its configuration. |
| 153 | `enable` | Start it at boot. |
| 154 | `disable` | Don't start it at boot. |

### UnitAction {#rookery_host_v1_unitaction}

struct 174. An action on a unit.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `unit` | string | The unit. |
| 1 | `verb` | [UnitVerb](#rookery_host_v1_unitverb) | What to do. |

### LogQuery {#rookery_host_v1_logquery}

struct 175. Which journal entries.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `unit` | string, optional | Only this unit's. |
| 1 | `since` | timestamp, optional | From this time. |
| 2 | `after` | [Cursor](#rookery_host_v1_cursor), optional | After this entry's cursor, instead of since. |
| 3 | `priority` | uint, optional | Only entries at this priority or more urgent, from 0 (emerg) to 7 (debug). |
| 4 | `limit` | uint, optional | At most this many entries, for read. |

### JournalEntry {#rookery_host_v1_journalentry}

struct 176. One journal entry.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `cursor` | [Cursor](#rookery_host_v1_cursor) | Its position, for after. |
| 1 | `at` | timestamp | When it was logged. |
| 2 | `unit` | string, optional | Its unit. |
| 3 | `priority` | uint | Its priority, from 0 to 7. |
| 4 | `message` | string | Its message. |
| 5 | `pid` | uint, optional | The process that logged it. |

### JournalPage {#rookery_host_v1_journalpage}

struct 177. Journal entries, oldest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `entries` | list&lt;[JournalEntry](#rookery_host_v1_journalentry)> | The entries. |
| 1 | `next` | [Cursor](#rookery_host_v1_cursor), optional | The cursor to read on from. |

### Process {#rookery_host_v1_process}

struct 178. A process on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `pid` | uint | Its id. |
| 1 | `ppid` | uint | Its parent's id. |
| 2 | `user` | string | The account it runs as. |
| 3 | `name` | string | Its name. |
| 4 | `command` | list&lt;string> | Its command line. |
| 5 | `state` | string | Its state letter, such as R or S. |
| 6 | `cpu` | float64 | Its CPU use, from 0 to the number of CPUs. |
| 7 | `memory` | uint | Its resident memory in bytes. |
| 8 | `startedAt` | timestamp | When it started. |

### ProcessSignal {#rookery_host_v1_processsignal}

struct 179. A signal for a process.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `pid` | uint | The process. |
| 1 | `signal` | [Signal](#rookery_host_v1_signal) | The signal. |

### ApplyRequest {#rookery_host_v1_applyrequest}

struct 187. A provisioning bundle to apply.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `bundle` | bytes stream | The bundle: the role, the features, the variables and the secrets of one apply, as a tar archive. |
| 1 | `sha256` | bytes | The bundle's SHA-256. A bundle that does not match is refused. |
| 2 | `revision` | uint | The profile revision it was built from. |
| 3 | `check` | bool | Only report what would change. |
| 4 | `tags` | list&lt;string> | Only the tasks with these tags. Empty: all. |
| 5 | `features` | list&lt;[AppliedFeature](#rookery_host_v1_appliedfeature)> | The features the profile lists, in its order, each with its definition and its config. rookeryd hands them to the role and, once the apply succeeds, publishes a facet for each. |

### TaskStatus {#rookery_host_v1_taskstatus}

enum 188. How a task of an apply went.

| Sigil | Value | |
|---|---|---|
| 159 | `ok` | It changed nothing. |
| 160 | `changed` | It changed something. |
| 161 | `failed` | It failed. |
| 162 | `skipped` | It did not apply. |

### TaskEvent {#rookery_host_v1_taskevent}

struct 189. A task of an apply that ended.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `play` | string | The play. |
| 1 | `task` | string | The task. |
| 2 | `status` | [TaskStatus](#rookery_host_v1_taskstatus) | How it went. |
| 3 | `durationMs` | uint | How long it took. |

### ApplyResult {#rookery_host_v1_applyresult}

struct 190. How an apply ended.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `ok` | bool | Whether it succeeded. |
| 1 | `revision` | uint | The revision applied. |
| 2 | `changed` | uint | Tasks that changed something. |
| 3 | `failed` | uint | Tasks that failed. |
| 4 | `skipped` | uint | Tasks skipped. |
| 5 | `failure` | [Failure](#rookery_host_v1_failure), optional | Why it failed. |

### ApplyEvent {#rookery_host_v1_applyevent}

union 191. One event of an apply.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `log` | [LogItem](#rookery_host_v1_logitem) | A line of its output. |
| 1 | `task` | [TaskEvent](#rookery_host_v1_taskevent) | A task ended. |
| 2 | `result` | [ApplyResult](#rookery_host_v1_applyresult) | The apply ended. Always the last event. |

### Lighthouse {#rookery_host_v1_lighthouse}

struct 192. A Nebula lighthouse.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `overlay` | string | Its overlay address. |
| 1 | `public` | list&lt;string> | Where it is reached from outside, as host:port. |

### PendingConfig {#rookery_host_v1_pendingconfig}

struct 193. A mesh configuration that reverts unless it is confirmed.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | Its revision. |
| 1 | `revertAt` | timestamp | When it reverts. |

### MeshStatus {#rookery_host_v1_meshstatus}

struct 194. The host's place on the mesh.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `address` | string | Its overlay address. |
| 1 | `groups` | list&lt;string> | The groups its certificate names. |
| 2 | `fingerprint` | bytes | Its certificate's fingerprint. |
| 3 | `expiresAt` | timestamp | When its certificate expires. It renews at half-life. |
| 4 | `caFingerprints` | list&lt;bytes> | The CAs it trusts. |
| 5 | `revision` | uint | The revision of its configuration. |
| 6 | `pending` | [PendingConfig](#rookery_host_v1_pendingconfig), optional | A change waiting for confirmation. |
| 7 | `blocklistSize` | uint | How many certificates it blocks. |

### FirewallRule {#rookery_host_v1_firewallrule}

struct 195. One inbound rule of the host's Nebula firewall.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `port` | string | A port, a range such as 1000-2000, or any. |
| 1 | `protocol` | [Protocol](#rookery_host_v1_protocol), optional | tcp or udp. Absent: both. |
| 2 | `groups` | list&lt;string> | The groups that may reach it. Empty: no one. |

### MeshConfig {#rookery_host_v1_meshconfig}

struct 196. The host's mesh configuration, as Rookery computes it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | Its revision. Each change has a higher one. |
| 1 | `caCertificates` | list&lt;bytes> | The CAs to trust. |
| 2 | `blocklist` | list&lt;bytes> | Fingerprints of revoked certificates. |
| 3 | `lighthouses` | list&lt;[Lighthouse](#rookery_host_v1_lighthouse)> | The lighthouses. |
| 4 | `firewall` | list&lt;[FirewallRule](#rookery_host_v1_firewallrule)> | The inbound firewall. |
| 5 | `mtu` | uint | The TUN device's MTU, at least 1280. |
| 6 | `confirmWithinMs` | uint | Revert unless Mesh.confirm comes within this. 0: confirmed at once. |
| 7 | `names` | map&lt;string, string>, optional | The mesh's stable names, such as hub.mesh.internal, and their overlay addresses, for /etc/hosts. |

### Renewed {#rookery_host_v1_renewed}

struct 197. A certificate the host just got.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `fingerprint` | bytes | Its fingerprint. |
| 1 | `expiresAt` | timestamp | When it expires. |

### Listener {#rookery_host_v1_listener}

struct 199. A socket listening on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `address` | string | The address it listens on. |
| 1 | `port` | uint | Its port. |
| 2 | `protocol` | [Protocol](#rookery_host_v1_protocol) | tcp or udp. |
| 3 | `process` | string, optional | The program that listens. |

### PortConnect {#rookery_host_v1_portconnect}

struct 200. A TCP connection to the host's loopback.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `port` | uint | A port on 127.0.0.1 that a feature declares. |
| 1 | `data` | bytes stream | What the caller sends, until it ends the call. |

### EndpointDial {#rookery_host_v1_endpointdial}

struct 201. A TCP connection to an address on one of the host's networks.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `address` | string | An IP address or a DNS name on a network of the host's own interfaces. |
| 1 | `port` | uint | A port, from 1 to 65535. |
| 2 | `data` | bytes stream | What the caller sends, until it ends the call. |

### AppliedFeature {#rookery_host_v1_appliedfeature}

struct 202. A feature an apply applies.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `plugin` | string | The plugin's id. |
| 1 | `version` | string | The plugin's version. |
| 2 | `definition` | [FeatureDefinition](#rookery_host_v1_featuredefinition) | The feature, as the plugin's stored definition has it. |
| 3 | `config` | bytes | The profile's value of the feature: a Config of the definition's facet, encoded, with every default filled in. It holds the feature's secrets. |
| 4 | `interfaces` | list&lt;bytes>, optional | For a feature with a service: the canonical interface documents its plugin declares, which the service's facets may claim. rookeryd lists them in its node's sparrow.interfaceDocuments, so the hub holds none of them. |

### ForwardPort {#rookery_host_v1_forwardport}

struct 203. A port on the host's loopback that an applied feature declares.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `feature` | string | The feature, as plugin/feature. |
| 1 | `port` | uint | The port. |
| 2 | `name` | string | Its name within the feature, such as rdp. |
| 3 | `label` | string | Its name for people. |
| 4 | `protocol` | string | What it speaks: rdp, vnc, http or tcp. |

### RookerydUpdate {#rookery_host_v1_rookerydupdate}

struct 204. Updating rookeryd.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `force` | bool | Fetch and replace it even when the build that runs is the server's. |

### RookerydUpdated {#rookery_host_v1_rookerydupdated}

struct 205. How updating rookeryd went.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `from` | bytes | The SHA-256 of the program that ran. |
| 1 | `to` | bytes | The SHA-256 of the program in place now. |
| 2 | `version` | string | The version in place now. |
| 3 | `updated` | bool | Whether the program was replaced. rookeryd then restarts, which ends the host's processes; its terminals keep running. |

### StatAs {#rookery_host_v1_statas}

struct 206. A path to look at as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `path` | string | Its absolute path, inside one of the account's roots. |

### ListAs {#rookery_host_v1_listas}

struct 207. A folder to list as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `path` | string | Its absolute path, inside one of the account's roots. |
| 2 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 3 | `after` | [Cursor](#rookery_host_v1_cursor), optional | Go on after this position, from next of the previous page. |

### ReadAs {#rookery_host_v1_readas}

struct 208. A file to read as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `path` | string | Its absolute path, inside one of the account's roots. |
| 2 | `offset` | uint, optional | From this byte. |
| 3 | `length` | uint, optional | At most this many bytes. |

### WriteAs {#rookery_host_v1_writeas}

struct 209. A file to write as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `path` | string | Its absolute path, inside a writable root of the account. Missing folders are made. |
| 2 | `data` | bytes stream | Its new content. |
| 3 | `ifMatch` | bytes, optional | Write only while the file's SHA-256 is this. Empty: only if it does not exist. |
| 4 | `overwrite` | bool | Replace a file that exists. Implied by ifMatch. |
| 5 | `mode` | uint, optional | Its permission bits. 0644 by default. |

### RemoveAs {#rookery_host_v1_removeas}

struct 210. A path to remove as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `path` | string | Its absolute path, inside a writable root of the account, never a root itself. |
| 2 | `recursive` | bool | Also a folder with what it holds. |

### LocalAccount {#rookery_host_v1_localaccount}

struct 211. An account the file methods may act as.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | What to name it as: root, agent, operator or the account's own name. |
| 1 | `user` | string | Its system account. |
| 2 | `uid` | uint | Its uid. |
| 3 | `home` | string | Its home folder. |
| 4 | `roots` | list&lt;[FileRoot](#rookery_host_v1_fileroot)> | Where it may go, its home or the whole system first. |

### LspServer {#rookery_host_v1_lspserver}

struct 212. A language server rookeryd can run for the editor.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name, such as gopls. |
| 1 | `languages` | list&lt;string> | The language ids it serves: go, typescript, rust... |
| 2 | `extensions` | list&lt;string> | The file extensions it serves, with the dot, to pick a server for a file. |
| 3 | `rootMarkers` | list&lt;string> | File names that mark a project's root, such as go.mod: the workspace is the nearest folder above a file that has one. |
| 4 | `source` | string | builtin, or config for one a file in /etc/rookery/lsp.d declares. |
| 5 | `available` | bool | Whether its program is on the agent's PATH. |

### LspConnect {#rookery_host_v1_lspconnect}

struct 213. A language server to run, and the stream to it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `server` | string | A server's name from Lsp.servers. |
| 1 | `workspace` | string | The project's folder: an absolute path, where the server runs. |
| 2 | `data` | bytes stream | What the client sends the server, as LSP frames (Content-Length headers), until it ends the call. |

### ComposeFile {#rookery_host_v1_composefile}

struct 400. A file of a project, written beside its compose.yaml.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Where, relative to the project's folder, such as files/0-nginx.conf. No .. and no absolute paths. |
| 1 | `content` | bytes | Its content. |
| 2 | `mode` | uint, optional | Its mode; 0644 by default. |

### ComposeDeploy {#rookery_host_v1_composedeploy}

struct 401. A project to write and bring up.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `project` | string | The project: the service's id as 32 hex digits. Compose runs it as rookery-&lt;project>. |
| 1 | `compose` | string | The Compose file. It holds no secret values. |
| 2 | `env` | map&lt;string, string> | Secret variables. Written to secrets.env with mode 0600 and given to docker compose in its environment, never on a command line or in a log. |
| 3 | `files` | list&lt;[ComposeFile](#rookery_host_v1_composefile)> | Files the Compose file mounts. Files of the folder not listed are removed. |
| 4 | `pull` | bool | Pull the images even when the engine has them. |
| 5 | `name` | string, optional | The service's name, for people. |
| 6 | `revision` | uint, optional | The revision of the service it is. |

### ComposeVerb {#rookery_host_v1_composeverb}

enum 402. What to do with a project.

| Sigil | Value | |
|---|---|---|
| 400 | `start` | Start its containers. |
| 401 | `stop` | Stop its containers. |
| 402 | `restart` | Restart its containers. |
| 403 | `down` | Remove its containers and networks, then its folder. Named volumes stay unless removeVolumes. |

### ComposeAction {#rookery_host_v1_composeaction}

struct 403. An action on a project.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `project` | string | The project. |
| 1 | `verb` | [ComposeVerb](#rookery_host_v1_composeverb) | What to do. |
| 2 | `removeVolumes` | bool | With down: also remove the volumes the Compose file itself declares. Volumes made with createVolume are external to it and stay. |

### ContainerState {#rookery_host_v1_containerstate}

enum 404. What a container is doing. Readers treat values they don't know as unknown.

| Sigil | Value | |
|---|---|---|
| 404 | `created` | Made, never started. |
| 405 | `running` | Running. |
| 406 | `paused` | Paused. |
| 407 | `restarting` | Restarting. |
| 408 | `exited` | Its process ended. |
| 409 | `dead` | Broken; the engine could not remove it. |
| 410 | `removing` | Being removed. |
| 411 | `unknown` | The engine said something else. |

### ContainerHealth {#rookery_host_v1_containerhealth}

enum 405. A container's health check.

| Sigil | Value | |
|---|---|---|
| 412 | `none` | It has none. |
| 413 | `starting` | In its start period. |
| 414 | `healthy` | Passing. |
| 415 | `unhealthy` | Failing. |

### PublishedPort {#rookery_host_v1_publishedport}

struct 406. A container port published on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `container` | uint | The port in the container. |
| 1 | `host` | uint, optional | The port on the host. |
| 2 | `protocol` | [Protocol](#rookery_host_v1_protocol) | tcp or udp. |
| 3 | `address` | string, optional | The host address it is bound to. |

### ContainerInfo {#rookery_host_v1_containerinfo}

struct 407. A container of a project.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `id` | string | The engine's id. |
| 2 | `service` | string | Its service in the Compose file. |
| 3 | `state` | [ContainerState](#rookery_host_v1_containerstate) | What it is doing. |
| 4 | `health` | [ContainerHealth](#rookery_host_v1_containerhealth) | Its health check. |
| 5 | `status` | string | The engine's words for it, such as Up 2 minutes. |
| 6 | `image` | string | Its image. |
| 7 | `exitCode` | int, optional | How it ended, once it has. |
| 8 | `ports` | list&lt;[PublishedPort](#rookery_host_v1_publishedport)> | Its published ports. |

### ProjectStatus {#rookery_host_v1_projectstatus}

struct 408. A project on the host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `project` | string | The project. |
| 1 | `deployed` | bool | Whether its folder is there. |
| 2 | `deployedAt` | timestamp, optional | When its Compose file was last written. |
| 3 | `sha256` | bytes, optional | The SHA-256 of its Compose file. |
| 4 | `name` | string, optional | The service's name when it was deployed. |
| 5 | `revision` | uint, optional | The revision deployed. |
| 6 | `containers` | list&lt;[ContainerInfo](#rookery_host_v1_containerinfo)> | Its containers, stopped ones too. |

### ComposeLogs {#rookery_host_v1_composelogs}

struct 409. Which logs of a project.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `project` | string | The project. |
| 1 | `tail` | uint, optional | The last this many lines of each container first; 100 by default. |
| 2 | `follow` | bool | Then each new line, until the caller ends the call. |
| 3 | `service` | string, optional | Only this service of the Compose file. |

### DockerVolume {#rookery_host_v1_dockervolume}

struct 410. A volume on the host's engine.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `driver` | string | Its driver, such as local. |
| 2 | `labels` | [Labels](#rookery_host_v1_labels) | Its labels. rookery.volume=&lt;name> marks Rookery's. |
| 3 | `mountpoint` | string, optional | Where its data is on the host. |
| 4 | `createdAt` | timestamp, optional | When it was made. |
| 5 | `sizeBytes` | uint, optional | How much it holds, when measured. |
| 6 | `containers` | list&lt;string> | The containers that mount it, stopped ones too. |
| 7 | `projects` | list&lt;string> | The projects of those containers, from their rookery.service label. |

### VolumeCreate {#rookery_host_v1_volumecreate}

struct 411. A volume to make.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name: letters, digits, _, . and -, starting with a letter or digit. |
| 1 | `labels` | [Labels](#rookery_host_v1_labels) | More labels. rookery.volume=&lt;name> is always set. |
| 2 | `owner` | string, optional | uid:gid to give its root folder once it is made, for images that do not run as root. |

### VolumeQuery {#rookery_host_v1_volumequery}

struct 412. Which volumes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `all` | bool | Every volume, not only Rookery's. |
| 1 | `sizes` | bool | Measure how much each holds, which takes longer. |

### TerminalAgent {#rookery_host_v1_terminalagent}

struct 413. What the program in a terminal reports about its work, through the Program Status Protocol (OSC 7501) in its output or its terminal's status socket.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `state` | string | idle, working, blocked, done or error, as the program reports it. Readers treat other words as idle. |
| 1 | `message` | string, optional | What it says about it. |
| 2 | `title` | string, optional | What it works on: its own title, else the terminal's. |
| 3 | `app` | string, optional | The program, by the id it reports. |
| 4 | `blockedOn` | string, optional | When blocked: permission, question or auth. |
| 5 | `progress` | uint, optional | From 0 to 100, when it says. |
| 6 | `since` | timestamp, optional | When the state last changed. |
| 7 | `source` | string, optional | Where it came from: report, through the terminal's status socket, or terminal, from the program's OSC 7501 sequences in its output. |

### SessionEvent {#rookery_host_v1_sessionevent}

struct 414. A change to the sessions.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | [SessionEventKind](#rookery_host_v1_sessioneventkind) | What it tells. |
| 1 | `sessions` | list&lt;[Session](#rookery_host_v1_session)> | The sessions: all of them in a snapshot, the one that changed otherwise. |
| 2 | `removed` | [SessionId](#rookery_host_v1_sessionid), optional | The session that is gone. |
| 3 | `change` | string, optional | What changed, such as created, status, title, labels, size, finished or keep. |

### TerminalsStatus {#rookery_host_v1_terminalsstatus}

struct 415. The host's terminal holder, for the agent's terminals.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `available` | bool | Whether terminals work: the holder runs or started. |
| 1 | `managed` | bool | Always set: rookeryd starts the holder from its own program. |
| 2 | `path` | string | The program rookeryd starts holders from. |
| 3 | `version` | string, optional | The version of the program the holder runs. A holder keeps it until it holds no terminals. |
| 4 | `generation` | uint, optional | The version of the protocol rookeryd and the holder speak. |
| 5 | `missing` | list&lt;string> | Always empty. |
| 6 | `minimum` | string | Removed. |
| 7 | `problem` | string, optional | What is wrong, when something is. |
| 8 | `checkedAt` | timestamp | Removed. |

### SessionEventKind {#rookery_host_v1_sessioneventkind}

enum 416. What a session event tells.

| Sigil | Value | |
|---|---|---|
| 416 | `snapshot` | Every session the caller may use, now. |
| 417 | `changed` | A session started or changed. |
| 418 | `removed` | A session is gone. |

### TerminalTemplate {#rookery_host_v1_terminaltemplate}

struct 417. A role a terminal can be started as, such as a reviewer: a command and the instructions sent first. A host declares them in /etc/rookery/templates.d.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `description` | string | What it is for. |
| 2 | `command` | string | The command it runs. |
| 3 | `error` | string, optional | Why it cannot be used, when it cannot. |

### TerminalRun {#rookery_host_v1_terminalrun}

struct 418. A program or a template to run in a terminal as the agent account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `template` | string, optional | A template's name, from templates. |
| 1 | `command` | list&lt;string> | The program and its arguments. Empty, without a template: the agent's shell. |
| 2 | `task` | string, optional | The first message: a template sends it after its instructions once its program has drawn itself and gone quiet; a command gets it as its last argument. |
| 3 | `title` | string, optional | A title. |
| 4 | `cwd` | string, optional | The folder to start in. The agent's home by default. |
| 5 | `env` | map&lt;string, string> | Variables to add to its environment. |
| 6 | `labels` | map&lt;string, string> | Labels to give it. |
| 7 | `keep` | bool | Replace a lost program with a shell. |
| 8 | `size` | [TermSize](#rookery_host_v1_termsize), optional | Its size until a viewer attaches. |

### TerminalWaited {#rookery_host_v1_terminalwaited}

struct 419. How a wait ended.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `ended` | bool | False when the timeout came first: the program still works. |
| 1 | `reason` | string | status (it went quiet), exit, output, timeout or not_started. |
| 2 | `status` | string, optional | working or idle then. |
| 3 | `exitCode` | int, optional | How the program ended, when it did. |
| 4 | `turn` | uint | The program's turn: it goes up each time the program goes quiet after writing. |

### TerminalTurn {#rookery_host_v1_terminalturn}

struct 420. What typing into a terminal did.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `turn` | uint | The program's turn when it went in. |
| 1 | `status` | string, optional | working or idle when it went in. |
| 2 | `started` | bool, optional | Whether the program wrote within 5 seconds. |
| 3 | `waited` | [TerminalWaited](#rookery_host_v1_terminalwaited), optional | With wait: how that turn ended. |

### TerminalSend {#rookery_host_v1_terminalsend}

struct 421. Text to paste into a terminal and submit with Enter.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `text` | string | The text. It is never recorded. |
| 2 | `force` | bool | Type although the terminal's program reports it waits on a person (blocked). Without it, send refuses then. |
| 3 | `onlyIf` | string, optional | idle or working: type only when the program is exactly this. |
| 4 | `wait` | bool | Then wait for the turn it started. |
| 5 | `timeoutMs` | uint, optional | With wait: at most this long, 180 seconds by default. |

### TerminalKeys {#rookery_host_v1_terminalkeys}

struct 422. Keys to press in a terminal.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `keys` | list&lt;string> | Key names: enter, esc, tab, up, ctrl+c, alt+x, f5, a. |

### TerminalWait {#rookery_host_v1_terminalwait}

struct 423. Waiting on a terminal's program.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `output` | string, optional | Until what it prints from now on, without escape sequences, contains this text. Absent: until it goes quiet. |
| 2 | `timeoutMs` | uint, optional | At most this long, 180 seconds by default. |

### TerminalInterrupt {#rookery_host_v1_terminalinterrupt}

struct 424. Stopping what a terminal's program does.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `timeoutMs` | uint, optional | How long to watch for an effect, 10 seconds by default. |
| 2 | `key` | string, optional | esc or ctrl+c. Absent: esc when the terminal's program reports its status, else ctrl+c. |

### TerminalInterrupted {#rookery_host_v1_terminalinterrupted}

struct 425. What pressing the stop key did.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `outcome` | string | stopped, exited, still_working or unknown. |
| 1 | `key` | string | The key pressed. |

### TerminalPut {#rookery_host_v1_terminalput}

struct 426. A file to put beside a terminal for its program to read, such as a pasted image.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `name` | string | The file's name, kept so its extension stays. |
| 2 | `data` | bytes stream | Its content, at most 8 MiB. |

### TerminalPlaced {#rookery_host_v1_terminalplaced}

struct 427. Where a file landed.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its path on the host. It is removed with the terminal. |
| 1 | `bytes` | uint | Its size. |

### TerminalLabels {#rookery_host_v1_terminallabels}

struct 428. Labels to set on a terminal.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `labels` | map&lt;string, string> | key=value to set; an empty value removes the label. Keys starting with rookery. are rookeryd's. |

### TerminalKeep {#rookery_host_v1_terminalkeep}

struct 429. Whether a terminal replaces a lost program with a shell.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `session` | [SessionId](#rookery_host_v1_sessionid) | The terminal. |
| 1 | `keep` | bool | Whether it does. |

### WatchSessions {#rookery_host_v1_watchsessions}

struct 446. Which sessions to watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `sessions` | list&lt;[SessionId](#rookery_host_v1_sessionid)> | The sessions, at least one. Events come only for these, and the snapshot holds those of them that exist and the caller may use. A session that doesn't exist yet is heard of when it appears. |

### RenameRequest {#rookery_host_v1_renamerequest}

struct 447. A path to rename, or move within its root.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `from` | string | Its absolute path, inside a writable root, never a root itself. |
| 1 | `to` | string | Where it goes: an absolute path in the same root, whose folder exists and which nothing is at. |

### RenameAs {#rookery_host_v1_renameas}

struct 448. A path to rename as an account.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | string | The account to act as: root, agent, operator or an account's own name. |
| 1 | `from` | string | Its absolute path, inside a writable root of the account, never a root itself. |
| 2 | `to` | string | Where it goes: an absolute path in the same root, whose folder exists and which nothing is at. |

### HostType {#rookery_host_v1_hosttype}

enum 560. What Rookery does with a host. Readers handle values they don't know.

| Sigil | Value | |
|---|---|---|
| 560 | `managed` | rookeryd and box: sessions, files, units, logs, actions and secrets. |
| 561 | `nest` | Also applying, roll-outs and plugin features, such as engines that host machines. |
| 562 | `workstation` | The whole profile: accounts, the desktop and what plugins install. |

### FeatureDefinition {#rookery_host_v1_featuredefinition}

struct 577. A host feature: what an apply installs and runs on a host that lists it, and the actions it brings.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id within the plugin, such as engine: lowercase letters, digits, - and _. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it does. |
| 3 | `hostTypes` | list&lt;[HostType](#rookery_host_v1_hosttype)> | The host types a profile may list it on. |
| 4 | `requires` | list&lt;string> | Features a profile lists before it, as plugin/feature. |
| 5 | `packages` | list&lt;string> | Ubuntu packages the apply installs. |
| 6 | `tasks` | string, optional | The Ansible tasks the apply runs, a file in the plugin's folder. |
| 7 | `script` | string, optional | The script its actions run, a file in the plugin's folder, with the action's name as its first argument. |
| 8 | `units` | list&lt;string> | The systemd units it runs. |
| 9 | `guide` | string, optional | A guide for agents the apply installs, a file or a Jinja template in the plugin's folder. |
| 10 | `offers` | list&lt;[Offer](#rookery_host_v1_offer)> | The provisioner types a nest offers once the feature is applied. |
| 11 | `facet` | bytes | Its Sparrow facet document: the struct type Config, which a profile's value of the feature is, and its actions as methods of the service Actions. Fields carry rookery.ui.* annotations; methods rookery.ui.label, rookery.confirm, rookery.account and rookery.extends. |
| 12 | `ports` | list&lt;[PortDefinition](#rookery_host_v1_portdefinition)>, optional | The ports on the host's loopback its services listen on, which callers with use on the host may reach through Network.connect. |
| 13 | `recommended` | list&lt;[HostType](#rookery_host_v1_hosttype)>, optional | The host types it is on by default for, in a new profile: some of hostTypes. |
| 14 | `terminalProfiles` | list&lt;string> | Removed. |
| 15 | `service` | [ServiceDefinition](#rookery_host_v1_servicedefinition), optional | A program rookeryd keeps running on a host where the feature is applied. It speaks Sparrow on its standard input and output, and rookeryd publishes its facets under the host's node. |

### Offer {#rookery_host_v1_offer}

struct 578. A provisioner type a feature offers.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `type` | string | Its name within the plugin, such as vm: the provisioner type is plugin/type. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it makes. |

### PortDefinition {#rookery_host_v1_portdefinition}

struct 587. A port on the host's loopback a feature's service listens on.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `port` | uint | The port, from 1 to 65535. |
| 1 | `name` | string | Its name within the feature, such as rdp: lowercase letters, digits and -. |
| 2 | `label` | string | Its name for people. |
| 3 | `protocol` | string, optional | What it speaks, for clients to pick a program: rdp, vnc, http or tcp. tcp when absent. |

### ServiceDefinition {#rookery_host_v1_servicedefinition}

struct 588. A feature's service: a program rookeryd starts as an account, restarts when it ends, and stops when the feature is no longer applied. It is the Sparrow client on its standard input and output.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `command` | list&lt;string> | The program and its arguments. The program is an absolute path, or a name looked up on the account's PATH. |
| 1 | `account` | string, optional | The account it runs as: agent (the default) or root. |
| 2 | `facets` | list&lt;string> | The facets of its Hello that rookeryd publishes, by name: lowercase letters, digits, - and _. Each is published as host.&lt;id>.svc.&lt;plugin>.&lt;feature>.&lt;name>, and calls reach it with the caller's principal, groups and context as the hub set them. |
