# rookery.profiles@1 {#rookery_profiles_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Hosts' profiles, with revisions: what an apply makes of a host. And the catalogue of host types, role settings and plugin features a profile can hold.

- Version: 1.2.0
- Implemented by: rookery.profiles on node rookery
- Hash: `01538c9244b5a8eb2c51f9bd2a42a3a626f0ab4f238883b66bdb2f07e93633e93c`
- Vectors: vectors/rookery.profiles@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Profiles {#rookery_profiles_v1_service_0_profiles}

Hosts' profiles and what they can hold.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `get` | [HostId](#rookery_profiles_v1_hostid) | [Profile](#rookery_profiles_v1_profile) | use | not_found | A host's current profile. Needs view on it. (idempotent) |
| 1 | `getRevision` | [ProfileAt](#rookery_profiles_v1_profileat) | [Profile](#rookery_profiles_v1_profile) | use | not_found | A host's profile at an earlier revision. (idempotent) |
| 2 | `put` | [PutProfile](#rookery_profiles_v1_putprofile) | [Profile](#rookery_profiles_v1_profile) | use | invalid_argument, not_found, permission_denied, aborted | Stores a new revision of a host's profile. Needs manage on it. Apply it with rookery.hosts. |
| 3 | `check` | [CheckProfile](#rookery_profiles_v1_checkprofile) | list&lt;[Problem](#rookery_profiles_v1_problem)> | use |  | What is wrong with a profile; an empty list means it is valid. (idempotent) |
| 4 | `history` | [HistoryRequest](#rookery_profiles_v1_historyrequest) | list&lt;[ProfileRevision](#rookery_profiles_v1_profilerevision)> | use | not_found | The revisions of a host's profile, newest first. (idempotent) |
| 5 | `catalogue` | unit | [Catalogue](#rookery_profiles_v1_catalogue) | use |  | The host types, the role's settings and the installed plugins' features. (idempotent) |

## Types {#rookery_profiles_v1_types}

### Principal {#rookery_profiles_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### HostId {#rookery_profiles_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### Value {#rookery_profiles_v1_value}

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
| 8 | `list` | list&lt;[Value](#rookery_profiles_v1_value)> | A list of values. |
| 9 | `map` | [ValueMap](#rookery_profiles_v1_valuemap) | Values by name. |

### ValueMap {#rookery_profiles_v1_valuemap}

alias 80. Values by name.

Encoded as map&lt;string, [Value](#rookery_profiles_v1_value)>.

### Problem {#rookery_profiles_v1_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### PluginId {#rookery_profiles_v1_pluginid}

alias 98. A plugin's id, such as incus: lowercase letters, digits and -.

Encoded as string.

### FeatureUse {#rookery_profiles_v1_featureuse}

struct 128. A plugin feature a profile applies.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `feature` | string | The feature, as plugin/feature. |
| 1 | `config` | [ValueMap](#rookery_profiles_v1_valuemap) | Its config: a value of the feature's Config, by field name. A field left out takes its rookery.ui.default. A field marked rookery.ui.secret is not read back: a write sets it with a value, clears it with an empty one and keeps it when it is left out, and secrets lists the ones that have a value. |
| 2 | `secrets` | list&lt;string>, optional | The fields of its config marked rookery.ui.secret that have a value, never the values. Set by Rookery; a write ignores it. |

### Profile {#rookery_profiles_v1_profile}

struct 129. A host's profile at one revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_profiles_v1_hostid) | The host. |
| 1 | `revision` | uint | Its revision. The first is 1. |
| 2 | `type` | [HostType](#rookery_profiles_v1_hosttype) | What Rookery does with the host. |
| 3 | `features` | list&lt;[FeatureUse](#rookery_profiles_v1_featureuse)> | The plugin features, in the order they apply. |
| 4 | `settings` | [ValueMap](#rookery_profiles_v1_valuemap) | The role's settings: a value of the catalogue's role Settings, by field name. |
| 5 | `updatedAt` | timestamp | When this revision was made. |
| 6 | `updatedBy` | [Principal](#rookery_profiles_v1_principal) | Who made it. |

### ProfileDraft {#rookery_profiles_v1_profiledraft}

struct 130. A profile to check or store.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `type` | [HostType](#rookery_profiles_v1_hosttype) | What Rookery does with the host. |
| 1 | `features` | list&lt;[FeatureUse](#rookery_profiles_v1_featureuse)> | The plugin features. |
| 2 | `settings` | [ValueMap](#rookery_profiles_v1_valuemap) | The role's settings, by field name. |

### PutProfile {#rookery_profiles_v1_putprofile}

struct 131. A new revision of a host's profile.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_profiles_v1_hostid) | The host. |
| 1 | `base` | uint | The revision the change was made from. A stale one fails with aborted. |
| 2 | `profile` | [ProfileDraft](#rookery_profiles_v1_profiledraft) | The profile. |

### CheckProfile {#rookery_profiles_v1_checkprofile}

struct 132. A profile to check against a host.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_profiles_v1_hostid), optional | The host it is for, when there is one. |
| 1 | `profile` | [ProfileDraft](#rookery_profiles_v1_profiledraft) | The profile. |

### ProfileRevision {#rookery_profiles_v1_profilerevision}

struct 133. One revision of a profile.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint | Its number. |
| 1 | `at` | timestamp | When it was made. |
| 2 | `by` | [Principal](#rookery_profiles_v1_principal) | Who made it. |

### ProfileAt {#rookery_profiles_v1_profileat}

struct 134. A profile at a revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_profiles_v1_hostid) | The host. |
| 1 | `revision` | uint | The revision. |

### HistoryRequest {#rookery_profiles_v1_historyrequest}

struct 135. Revisions of a profile, newest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `host` | [HostId](#rookery_profiles_v1_hostid) | The host. |
| 1 | `before` | uint, optional | Only revisions before this one. |
| 2 | `limit` | uint, optional | At most this many. |

### TypeInfo {#rookery_profiles_v1_typeinfo}

struct 136. A host type.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `type` | [HostType](#rookery_profiles_v1_hosttype) | The type. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string | What it means. |

### FeatureInfo {#rookery_profiles_v1_featureinfo}

struct 137. A plugin feature a profile can list.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `feature` | string | Its id, as plugin/feature. |
| 1 | `plugin` | [PluginId](#rookery_profiles_v1_pluginid) | Its plugin. |
| 2 | `label` | string | Its name for people. |
| 3 | `description` | string, optional | What it installs. |
| 4 | `types` | list&lt;[HostType](#rookery_profiles_v1_hosttype)> | The host types it applies to. |
| 5 | `requires` | list&lt;string> | Features it needs before it. |
| 6 | `offers` | list&lt;string> | Provisioner types it offers once applied on a nest. |
| 7 | `facet` | bytes | Its Sparrow facet document, whose struct Config is what a profile's config of it is. Fields carry rookery.ui.* annotations. |
| 8 | `recommended` | list&lt;[HostType](#rookery_profiles_v1_hosttype)>, optional | The host types it is on by default for, in a new profile. |

### Catalogue {#rookery_profiles_v1_catalogue}

struct 138. What a profile can hold.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `types` | list&lt;[TypeInfo](#rookery_profiles_v1_typeinfo)> | The host types. |
| 1 | `role` | bytes | The role's own settings: a Sparrow facet document whose struct Settings has a field for each, with rookery.ui.* annotations, and rookery.hostTypes on one only some host types take. |
| 2 | `features` | list&lt;[FeatureInfo](#rookery_profiles_v1_featureinfo)> | The features of the installed plugins. |

### HostType {#rookery_profiles_v1_hosttype}

enum 560. What Rookery does with a host. Readers handle values they don't know.

| Sigil | Value | |
|---|---|---|
| 560 | `managed` | rookeryd and box: sessions, files, units, logs, actions and secrets. |
| 561 | `nest` | Also applying, roll-outs and plugin features, such as engines that host machines. |
| 562 | `workstation` | The whole profile: accounts, the desktop and what plugins install. |
