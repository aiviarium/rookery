# rookery.access@1 {#rookery_access_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Grants of view, use and manage on resources and records, with inheritance, and the caller's own levels.

- Version: 1.0.0
- Implemented by: rookery.access on node rookery
- Hash: `014d97a2070ba4e6c10da65e493cca9f88dbb44e1fbded229bc54eb481dc7e46a9`
- Vectors: vectors/rookery.access@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Access {#rookery_access_v1_service_0_access}

Grants on resources.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `grant` | [GrantRequest](#rookery_access_v1_grantrequest) | [Grant](#rookery_access_v1_grant) | use | invalid_argument, not_found, permission_denied | Grants a principal a level on a resource. Needs manage on it. |
| 1 | `revoke` | [RevokeRequest](#rookery_access_v1_revokerequest) | unit | use | not_found, permission_denied | Takes a principal's grant on a resource away, and ends its open streams there. (idempotent) |
| 2 | `grants` | [Uri](#rookery_access_v1_uri) | [GrantList](#rookery_access_v1_grantlist) | use | not_found, permission_denied | Who holds what on a resource. Needs manage on it. (idempotent) |
| 3 | `level` | [Uri](#rookery_access_v1_uri) | [Held](#rookery_access_v1_held) | use |  | The level the caller holds on a resource. (idempotent) |
| 4 | `filter` | [FilterRequest](#rookery_access_v1_filterrequest) | list&lt;[Uri](#rookery_access_v1_uri)> | use | invalid_argument | Those of some resources the caller holds a level on, in one call. (idempotent) |
| 5 | `levelOf` | [LevelOfRequest](#rookery_access_v1_levelofrequest) | [Held](#rookery_access_v1_held) | use | permission_denied | The level another principal holds on a resource. Needs manage on it. (idempotent) |

## Types {#rookery_access_v1_types}

### Principal {#rookery_access_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_access_v1_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### Level {#rookery_access_v1_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### Grant {#rookery_access_v1_grant}

struct 77. A level a principal holds on a resource.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `principal` | [Principal](#rookery_access_v1_principal) | Who holds it. |
| 1 | `resource` | [Uri](#rookery_access_v1_uri) | What it is on. |
| 2 | `level` | [Level](#rookery_access_v1_level) | The level. |
| 3 | `createdAt` | timestamp | When it was granted. |
| 4 | `createdBy` | [Principal](#rookery_access_v1_principal) | Who granted it. |

### GrantRequest {#rookery_access_v1_grantrequest}

struct 128. A level to grant.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_access_v1_uri) | The resource, such as host://&lt;hex> or provisioner://&lt;hex>. |
| 1 | `principal` | [Principal](#rookery_access_v1_principal) | Who gets it: a user, a group, a node, a plugin as plugin:&lt;id>, or * for everyone signed in. |
| 2 | `level` | [Level](#rookery_access_v1_level) | The level. It replaces a level the principal held there. |

### RevokeRequest {#rookery_access_v1_revokerequest}

struct 129. A grant to take away.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_access_v1_uri) | The resource. |
| 1 | `principal` | [Principal](#rookery_access_v1_principal) | Whose. |

### GrantList {#rookery_access_v1_grantlist}

struct 130. Who holds what on a resource.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_access_v1_uri) | The resource. |
| 1 | `owner` | [Principal](#rookery_access_v1_principal), optional | Who made it, who holds manage on it. |
| 2 | `grants` | list&lt;[Grant](#rookery_access_v1_grant)> | The grants on it. |
| 3 | `inherited` | list&lt;[Grant](#rookery_access_v1_grant)> | Grants it takes from the resources it is in, such as a space. |

### Held {#rookery_access_v1_held}

struct 131. A level held on a resource.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_access_v1_uri) | The resource. |
| 1 | `level` | [Level](#rookery_access_v1_level), optional | The level. Absent: none. |

### FilterRequest {#rookery_access_v1_filterrequest}

struct 132. Resources to check.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resources` | list&lt;[Uri](#rookery_access_v1_uri)> | The resources, at most 1000. |
| 1 | `level` | [Level](#rookery_access_v1_level) | The level to hold. |

### LevelOfRequest {#rookery_access_v1_levelofrequest}

struct 133. Someone else's level on a resource.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `principal` | [Principal](#rookery_access_v1_principal) | Whose level. |
| 1 | `resource` | [Uri](#rookery_access_v1_uri) | The resource. |
