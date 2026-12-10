# rookery.provisioners@1 {#rookery_provisioners_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The provisioner facets at the hub, with the caller's level on each and a check of its engine. Rookery stores no provisioners.

- Version: 1.0.0
- Implemented by: rookery.provisioners on node rookery
- Hash: `014fd8ce2df88b4020955db03c6a94ba490c4e1283d93dd11e230415e86a79bd9d`
- Vectors: vectors/rookery.provisioners@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Provisioners {#rookery_provisioners_v1_service_0_provisioners}

The provisioners at the hub.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | unit | list&lt;[ProvisionerInfo](#rookery_provisioners_v1_provisionerinfo)> | use |  | The provisioner facets at the hub the caller may view. (idempotent) |
| 1 | `check` | string | [Health](#rookery_provisioners_v1_health) | use | not_found | Asks a provisioner, by facet, whether its engine can be used now. (idempotent) |

## Types {#rookery_provisioners_v1_types}

### HostId {#rookery_provisioners_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### Level {#rookery_provisioners_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### ProvisionerInfo {#rookery_provisioners_v1_provisionerinfo}

struct 128. A provisioner at the hub.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `facet` | string | Its facet, host.&lt;id>.prov.&lt;plugin>.&lt;type>. |
| 1 | `type` | string | Its type, plugin/type, such as incus/vm. |
| 2 | `node` | [HostId](#rookery_provisioners_v1_hostid), optional | The host whose node offers it. |
| 3 | `label` | string | Its name for people, as it describes itself. |
| 4 | `description` | string, optional | What it makes. |
| 5 | `machines` | uint | How many machines Rookery holds that it made. |
| 6 | `level` | [Level](#rookery_provisioners_v1_level) | The caller's level on it. |

### ProvisionerState {#rookery_provisioners_v1_provisionerstate}

enum 522. Whether a provisioner can be used now.

| Sigil | Value | |
|---|---|---|
| 530 | `ready` | It answers and can make machines. |
| 531 | `degraded` | It answers but something is wrong; see the message. |
| 532 | `unreachable` | Its engine does not answer. |

### Detail {#rookery_provisioners_v1_detail}

struct 523. A labelled value for people, such as a pool and how full it is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `label` | string | The label. |
| 1 | `value` | string | The value. |

### Health {#rookery_provisioners_v1_health}

struct 524. Whether a provisioner can be used now.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `state` | [ProvisionerState](#rookery_provisioners_v1_provisionerstate) | Whether it can be used. |
| 1 | `message` | string, optional | Why, when it is not ready. |
| 2 | `details` | list&lt;[Detail](#rookery_provisioners_v1_detail)> | What it says of its engine. |
