# rookery.hosts@1 {#rookery_hosts_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The hosts Rookery keeps, by id: listing, watching, renaming, enrolling with an invite, removing, applying and roll-outs.

- Version: 1.5.0
- Implemented by: rookery.hosts on node rookery
- Hash: `01860f0850e0b61ebb5f43d45a0eb33d363b38c6e0257a0ffa946d52525da0309a`
- Vectors: vectors/rookery.hosts@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Hosts {#rookery_hosts_v1_service_0_hosts}

The hosts and their records.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [HostQuery](#rookery_hosts_v1_hostquery) | [HostPage](#rookery_hosts_v1_hostpage) | use |  | The hosts the caller may view, by name. (idempotent) |
| 1 | `get` | [HostId](#rookery_hosts_v1_hostid) | [HostInfo](#rookery_hosts_v1_hostinfo) | use | not_found | One host. (idempotent) |
| 2 | `getByName` | string | [HostInfo](#rookery_hosts_v1_hostinfo) | use | not_found | One host by its name. (idempotent) |
| 3 | `update` | [HostUpdate](#rookery_hosts_v1_hostupdate) | [HostInfo](#rookery_hosts_v1_hostinfo) | use | invalid_argument, not_found, already_exists, permission_denied | Renames a host or changes its labels. Needs manage on it. |
| 4 | `remove` | [RemoveHost](#rookery_hosts_v1_removehost) | [JobRef](#rookery_hosts_v1_jobref) | use | not_found, permission_denied | Removes a host with its grants, its certificate and its hub link, as a job. Needs manage on it. |
| 5 | `invite` | [HostInviteRequest](#rookery_hosts_v1_hostinviterequest) | [HostInvited](#rookery_hosts_v1_hostinvited) | manage | invalid_argument, already_exists | Adds a host, pending, with a one-time invite it joins with. |
| 6 | `watch` | [WatchHosts](#rookery_hosts_v1_watchhosts) | stream&lt;[HostEvent](#rookery_hosts_v1_hostevent)> | use |  | The hosts as they are, then every change, until the caller ends the call. |
| 7 | `sshKey` | unit | [ServerSshKey](#rookery_hosts_v1_serversshkey) | manage | failed_precondition | The server's SSH key, for a host's authorized_keys before add. |
| 8 | `probe` | [SshTarget](#rookery_hosts_v1_sshtarget) | [SshHostKey](#rookery_hosts_v1_sshhostkey) | manage | invalid_argument, failed_precondition | Reads a host's SSH host key without logging in, for the caller to confirm before add. |
| 9 | `add` | [HostAddRequest](#rookery_hosts_v1_hostaddrequest) | [HostAdded](#rookery_hosts_v1_hostadded) | manage | invalid_argument, already_exists, failed_precondition | Adds a host, pending, and enrols it over SSH from the server, as a job. A host that does not join is removed again. |

## Service 1: Actions {#rookery_hosts_v1_service_1_actions}

Applying hosts and updating their rookeryd.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 22 | `apply` | [ApplyRequest](#rookery_hosts_v1_applyrequest) | [JobRef](#rookery_hosts_v1_jobref) | use | not_found, permission_denied, failed_precondition | Builds the host's bundle and applies it on the host, as a job. Needs manage on it. |
| 23 | `rollout` | [RolloutRequest](#rookery_hosts_v1_rolloutrequest) | [JobRef](#rookery_hosts_v1_jobref) | manage | invalid_argument | Applies many hosts, a batch at a time, as one job. |
| 24 | `updateRookeryd` | [RookerydUpdateRequest](#rookery_hosts_v1_rookerydupdaterequest) | [JobRef](#rookery_hosts_v1_jobref) | use | not_found, permission_denied, failed_precondition | Updates the rookeryd of hosts to the server's build (Host.updateRookeryd), a few at a time, as one job. Needs manage on each host. |

## Types {#rookery_hosts_v1_types}

### Uri {#rookery_hosts_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Cursor {#rookery_hosts_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Labels {#rookery_hosts_v1_labels}

alias 67. Free key-value labels.

Encoded as map&lt;string, string>.

### HostId {#rookery_hosts_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### JobId {#rookery_hosts_v1_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### MachineId {#rookery_hosts_v1_machineid}

alias 72. The id of a machine a provisioner made, a UUIDv7.

Encoded as uuid.

### Level {#rookery_hosts_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_hosts_v1_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_hosts_v1_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_hosts_v1_uri), optional | What the job works on, such as host://&lt;hex>. |

### Value {#rookery_hosts_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_hosts_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_hosts_v1_valuemap) | Values by name. |

### ValueMap {#rookery_hosts_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_hosts_v1_value)>.

### Precondition {#rookery_hosts_v1_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### HostState {#rookery_hosts_v1_hoststate}

enum 128. Whether a host is there. Readers treat values they don't know as offline.

| Sigil | Value | |
|---|---|---|
| 128 | `pending` | Invited, not joined yet. |
| 129 | `online` | Its rookeryd is connected to the hub. |
| 130 | `offline` | Its rookeryd is not connected. |

### AppliedInfo {#rookery_hosts_v1_appliedinfo}

struct 129. The last apply of a host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | The profile revision applied. |
| 1 | `at` | timestamp | When it ended. |
| 2 | `ok` | bool | Whether it succeeded. |
| 3 | `job` | [JobId](#rookery_hosts_v1_jobid), optional | Its job. |

### HostInfo {#rookery_hosts_v1_hostinfo}

struct 130. A host as Rookery knows it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_hosts_v1_hostid) | Its id. |
| 1 | `name` | string | Its name, unique in the installation. It can change; the id cannot. |
| 2 | `facet` | string | Its facet, host.&lt;32 hex digits>. |
| 3 | `type` | [HostType](#rookery_hosts_v1_hosttype) | What Rookery does with it. |
| 4 | `state` | [HostState](#rookery_hosts_v1_hoststate) | Whether it is there. |
| 5 | `labels` | [Labels](#rookery_hosts_v1_labels) | Its labels. |
| 6 | `address` | string, optional | Its overlay address. |
| 7 | `version` | string, optional | The version of its rookeryd. |
| 8 | `behind` | bool | Whether its rookeryd is another build than the one the server offers for its system (rookery.release). |
| 9 | `profileRevision` | uint | Its profile's current revision. |
| 10 | `applied` | [AppliedInfo](#rookery_hosts_v1_appliedinfo), optional | Its last apply. |
| 11 | `machine` | [MachineId](#rookery_hosts_v1_machineid), optional | The machine it is, when a provisioner made it. |
| 12 | `sessions` | uint | How many sessions run on it, by anyone. |
| 13 | `lastSeenAt` | timestamp, optional | When it was last connected. |
| 14 | `createdAt` | timestamp | When it was added. |
| 15 | `level` | [Level](#rookery_hosts_v1_level) | The caller's level on it. |
| 16 | `problem` | [Precondition](#rookery_hosts_v1_precondition), optional | What is wrong with it, with what to do. |
| 17 | `build` | bytes, optional | The SHA-256 of its rookeryd's program, once Rookery has read it. |
| 18 | `arch` | string, optional | Its architecture, such as amd64, once Rookery has read it. |
| 19 | `quarantined` | list&lt;[QuarantinedFacet](#rookery_hosts_v1_quarantinedfacet)>, optional | Facets of the host the hub quarantined rather than admitting, each with why. |

### HostQuery {#rookery_hosts_v1_hostquery}

struct 131. Which hosts.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `text` | string, optional | Only those whose name contains this. |
| 1 | `types` | list&lt;[HostType](#rookery_hosts_v1_hosttype)> | Only these types. Empty: all. |
| 2 | `states` | list&lt;[HostState](#rookery_hosts_v1_hoststate)> | Only these states. Empty: all. |
| 3 | `labels` | [Labels](#rookery_hosts_v1_labels) | Only those with all these labels. |
| 4 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 5 | `after` | [Cursor](#rookery_hosts_v1_cursor), optional | Go on after this position, from next of the previous page. |

### HostPage {#rookery_hosts_v1_hostpage}

struct 132. A page of hosts, by name.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `hosts` | list&lt;[HostInfo](#rookery_hosts_v1_hostinfo)> | The hosts the caller may view. |
| 1 | `next` | [Cursor](#rookery_hosts_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### HostUpdate {#rookery_hosts_v1_hostupdate}

struct 133. Changes to a host's record. Absent fields stay.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_hosts_v1_hostid) | The host. |
| 1 | `name` | string, optional | A new name. |
| 2 | `labels` | [Labels](#rookery_hosts_v1_labels), optional | New labels, replacing the old. |

### RemoveHost {#rookery_hosts_v1_removehost}

struct 134. A host to remove.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_hosts_v1_hostid) | The host. |
| 1 | `destroyMachine` | bool | Also destroy its machine, when a provisioner made it. |

### HostInviteRequest {#rookery_hosts_v1_hostinviterequest}

struct 135. A host to add, which joins with an invite.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `type` | [HostType](#rookery_hosts_v1_hosttype) | What Rookery does with it. |
| 2 | `features` | list&lt;string> | Plugin features for its profile, as plugin/feature. |
| 3 | `labels` | [Labels](#rookery_hosts_v1_labels) | Its labels. |
| 4 | `expiresInMs` | uint, optional | How long the invite works. An hour by default, a day at most. |
| 5 | `featureUses` | list&lt;[FeatureUse](#rookery_hosts_v1_featureuse)>, optional | Plugin features with their config, after features, in this order. |

### HostInvited {#rookery_hosts_v1_hostinvited}

struct 136. A host added, waiting to join.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostInfo](#rookery_hosts_v1_hostinfo) | The host, pending. |
| 1 | `invite` | [Invite](#rookery_hosts_v1_invite) | The invite for rookery host join. |
| 2 | `cloudInit` | string, optional | A #cloud-config user-data document that installs Rookery and joins with the invite, for a new VM at a cloud provider or any image that runs cloud-init. A secret: it holds the invite. |
| 3 | `joinScript` | string, optional | A shell line that installs Rookery on any Linux machine and joins with the invite, run as root or with sudo. A secret: it holds the invite. |

### WatchHosts {#rookery_hosts_v1_watchhosts}

struct 137. Which hosts to watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `ids` | list&lt;[HostId](#rookery_hosts_v1_hostid)> | These hosts. Empty: every host the caller may view. |

### HostEvent {#rookery_hosts_v1_hostevent}

union 138. A change to a host.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `changed` | [HostInfo](#rookery_hosts_v1_hostinfo) | A host is new or changed; this is how it is now. |
| 1 | `removed` | [HostId](#rookery_hosts_v1_hostid) | A host was removed, or the caller may no longer view it. |
| 2 | `synced` | unit | Every host as it was when the call started has been sent. |

### ApplyRequest {#rookery_hosts_v1_applyrequest}

struct 141. An apply of a host's profile.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_hosts_v1_hostid) | The host. |
| 1 | `check` | bool | Only report what would change. |
| 2 | `tags` | list&lt;string> | Only these tags. Empty: all. |

### RolloutRequest {#rookery_hosts_v1_rolloutrequest}

struct 142. Applying many hosts.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `hosts` | list&lt;[HostId](#rookery_hosts_v1_hostid)> | These hosts. Empty: every host that can be applied. |
| 1 | `types` | list&lt;[HostType](#rookery_hosts_v1_hosttype)> | Only hosts of these types. Empty: all. |
| 2 | `batch` | uint | How many hosts at a time. 0: one. |
| 3 | `stopOnFailure` | bool | Stop at the first host that fails. |

### RookerydUpdateRequest {#rookery_hosts_v1_rookerydupdaterequest}

struct 143. Updating hosts' rookeryd to the server's build.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `hosts` | list&lt;[HostId](#rookery_hosts_v1_hostid)> | These hosts. Empty: every online host the caller manages that is behind. |
| 1 | `force` | bool | Replace it even on hosts that run the server's build. |

### ServerSshKey {#rookery_hosts_v1_serversshkey}

struct 144. The SSH key the server logs in to hosts with, made the first time it is asked for.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `publicKey` | string | Its public half, an authorized_keys line to put on a host. |
| 1 | `fingerprint` | string | Its SHA256 fingerprint. |

### SshTarget {#rookery_hosts_v1_sshtarget}

struct 145. A host's SSH server, as the server reaches it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `address` | string | Its name or address, with :port or not. |
| 1 | `port` | uint, optional | Its port; 22, or the one in address, by default. |

### SshHostKey {#rookery_hosts_v1_sshhostkey}

struct 146. A host's SSH host key, as the server sees it, for someone to confirm.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `address` | string | Where it was read: host:port. |
| 1 | `algorithm` | string | Its type, such as ssh-ed25519. |
| 2 | `fingerprint` | string | Its SHA256 fingerprint, as ssh-keygen -l shows it. |
| 3 | `known` | bool | Whether the server recorded this key for the address already. |
| 4 | `changed` | bool | Whether the server recorded another key for the address: logging in is refused until that record goes. |
| 5 | `knownHostsFile` | string | Where the server records host keys. |

### HostAddRequest {#rookery_hosts_v1_hostaddrequest}

struct 147. A host to enrol over SSH from the server: the server logs in, copies rookery over and runs rookery host join with a one-time invite.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `type` | [HostType](#rookery_hosts_v1_hosttype) | What Rookery does with it. |
| 2 | `features` | list&lt;string> | Plugin features for its profile, as plugin/feature. |
| 3 | `labels` | [Labels](#rookery_hosts_v1_labels) | Its labels. |
| 4 | `featureUses` | list&lt;[FeatureUse](#rookery_hosts_v1_featureuse)>, optional | Plugin features with their config, after features, in this order. |
| 5 | `target` | [SshTarget](#rookery_hosts_v1_sshtarget) | Its SSH server. |
| 6 | `user` | string, optional | Who to log in as; root by default. Another account needs sudo without a password, and becomes the agent account. |
| 7 | `password` | bytes, optional | A password to log in with once, when the server's key is not on the host yet. It is used for this enrolment only, then forgotten: never stored, logged or passed on a command line. The server's key is installed with it. |
| 8 | `hostKey` | string | The SHA256 fingerprint of the host key the caller confirmed, from probe. A host whose key the server has not recorded must answer with it. |
| 9 | `agent` | string, optional | The account sessions and files act as; by default the SSH user, or agent for root. |

### HostAdded {#rookery_hosts_v1_hostadded}

struct 148. A host being enrolled over SSH.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostInfo](#rookery_hosts_v1_hostinfo) | The host, pending until it joins. |
| 1 | `job` | [JobRef](#rookery_hosts_v1_jobref) | The job that enrols it, applies it when its profile applies, and waits until it is online. |

### FeatureUse {#rookery_hosts_v1_featureuse}

struct 149. A plugin feature for a new host's profile, as rookery.profiles has it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `feature` | string | The feature, as plugin/feature. |
| 1 | `config` | [ValueMap](#rookery_hosts_v1_valuemap) | Its config: a value of the feature's Config, by field name. A field left out takes its rookery.ui.default. |

### QuarantinedFacet {#rookery_hosts_v1_quarantinedfacet}

struct 150. A facet of the host the hub quarantined rather than admitting, and why.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `facet` | string | The quarantined facet's name. |
| 1 | `reason` | string | Why the hub quarantined it. |

### Invite {#rookery_hosts_v1_invite}

struct 544. A one-time credential that lets a machine join the mesh. Its token is shown once.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | uuid | Its id, to revoke it by. |
| 1 | `kind` | [InviteKind](#rookery_hosts_v1_invitekind) | Who it is for. |
| 2 | `token` | string | The invite itself, for rookery mesh join or rookery host join. A secret. |
| 3 | `expiresAt` | timestamp | When it stops working. |
| 4 | `uses` | uint | How many times it can still be used. |

### InviteKind {#rookery_hosts_v1_invitekind}

enum 545. Who an invite is for.

| Sigil | Value | |
|---|---|---|
| 544 | `person` | A person's machine, which gets a user certificate. |
| 545 | `host` | A host, which gets a host certificate and a link to the hub. |

### HostType {#rookery_hosts_v1_hosttype}

enum 560. What Rookery does with a host. Readers handle values they don't know.

| Sigil | Value | |
|---|---|---|
| 560 | `managed` | rookeryd and box: sessions, files, units, logs, actions and secrets. |
| 561 | `nest` | Also applying, roll-outs and plugin features, such as engines that host machines. |
| 562 | `workstation` | The whole profile: accounts, the desktop and what plugins install. |
