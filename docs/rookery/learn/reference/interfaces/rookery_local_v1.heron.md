# rookery.local@1 {#rookery_local_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

This rookery serve's own state, on the local socket only, for the CLI on the same machine.

- Version: 1.1.0
- Implemented by: rookery.local on rookery serve's local socket
- Hash: `01d6f2c49c03581b63407e5e41071661c55ba6b5400fa4dc8d8b809cc0feefa179`
- Vectors: vectors/rookery.local@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Local {#rookery_local_v1_service_0_local}

This server's own state.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `status` | unit | [Status](#rookery_local_v1_status) | use |  | This server's state. (idempotent) |
| 1 | `enrolNest` | [NestRequest](#rookery_local_v1_nestrequest) | [Nest](#rookery_local_v1_nest) | use | invalid_argument, already_exists, failed_precondition | Adds this server as a nest host: a host with a hub link and a profile, and no certificate of its own, since its rookeryd uses the server's Nebula. |

## Types {#rookery_local_v1_types}

### HostId {#rookery_local_v1_hostid}

alias 68. A host's id, a UUIDv7. Its 32 hex digits name the host's node, host.&lt;hex>.

Encoded as uuid.

### Status {#rookery_local_v1_status}

struct 128. How this rookery serve is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `leader` | bool | Whether it holds the leader lock. |
| 1 | `linked` | bool | Whether it holds the hub link. |
| 2 | `revision` | uint | The revision of the hub's document it last committed or saw. |
| 3 | `commits` | uint | How many documents it committed since it started leading. |
| 4 | `version` | string | Its version. |
| 5 | `leaderSince` | timestamp, optional | When it started leading. |

### NestRequest {#rookery_local_v1_nestrequest}

struct 129. This server as a nest host of its own.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | The host's name. |
| 1 | `features` | list&lt;string> | Plugin features for its profile, as plugin/feature. |

### Nest {#rookery_local_v1_nest}

struct 130. This server's own host, and how its rookeryd reaches the hub.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [HostId](#rookery_local_v1_hostid) | The host's id; its node is host.&lt;hex>. |
| 1 | `hub` | string | The hub's base URL on the mesh. |
| 2 | `pin` | bytes | The SHA-256 of the hub certificate's public key. |
| 3 | `credential` | bytes | The host's hub link credential. |
