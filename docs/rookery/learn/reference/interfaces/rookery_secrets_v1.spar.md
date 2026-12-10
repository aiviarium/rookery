# rookery.secrets@1 {#rookery_secrets_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Secrets sealed at rest, globally for a namespace or for one person.

- Version: 1.0.0
- Implemented by: rookery.secrets on node rookery
- Hash: `0121bc594d51d44f35ba2f990e0d1db6683a78cd37bf2b68f05ddfaa8e78045330`
- Vectors: vectors/rookery.secrets@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Secrets {#rookery_secrets_v1_service_0_secrets}

Secrets.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [SecretQuery](#rookery_secrets_v1_secretquery) | list&lt;[SecretInfo](#rookery_secrets_v1_secretinfo)> | use |  | The secrets the caller may see, without their values. (idempotent) |
| 1 | `get` | [SecretKey](#rookery_secrets_v1_secretkey) | bytes | use | not_found, permission_denied | A secret's value: a global one for its namespace's owner or an administrator, a person's for that person. (idempotent) |
| 2 | `set` | [SetSecret](#rookery_secrets_v1_setsecret) | unit | use | invalid_argument, permission_denied | Sets a secret. Its value is sealed. |
| 3 | `delete` | [SecretKey](#rookery_secrets_v1_secretkey) | unit | use | permission_denied | Removes a secret. (idempotent) |
| 4 | `rename` | [RenameSecret](#rookery_secrets_v1_renamesecret) | unit | use | not_found, already_exists, permission_denied | Gives a secret another name. |

## Types {#rookery_secrets_v1_types}

### Principal {#rookery_secrets_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### SecretScope {#rookery_secrets_v1_secretscope}

enum 128. Whose a secret is.

| Sigil | Value | |
|---|---|---|
| 128 | `global` | The namespace's, for the installation. |
| 129 | `user` | The caller's own. |

### SecretKey {#rookery_secrets_v1_secretkey}

struct 129. A secret.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `namespace` | string | The plugin, or rookery for the installation's own, such as host passwords and registry logins. |
| 1 | `name` | string | Its name. |
| 2 | `scope` | [SecretScope](#rookery_secrets_v1_secretscope) | Whose. |

### SecretInfo {#rookery_secrets_v1_secretinfo}

struct 130. A secret, without its value.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `key` | [SecretKey](#rookery_secrets_v1_secretkey) | Which. |
| 1 | `updatedAt` | timestamp | When it was set. |
| 2 | `updatedBy` | [Principal](#rookery_secrets_v1_principal) | Who set it. |

### SecretQuery {#rookery_secrets_v1_secretquery}

struct 131. Which secrets.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `namespace` | string, optional | Only this namespace's. |
| 1 | `scope` | [SecretScope](#rookery_secrets_v1_secretscope), optional | Only this scope's. |

### SetSecret {#rookery_secrets_v1_setsecret}

struct 132. A secret to set, new or changed.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `key` | [SecretKey](#rookery_secrets_v1_secretkey) | Which. |
| 1 | `value` | bytes | Its value. |

### RenameSecret {#rookery_secrets_v1_renamesecret}

struct 133. A secret to rename.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `key` | [SecretKey](#rookery_secrets_v1_secretkey) | Which. |
| 1 | `name` | string | Its new name. |
