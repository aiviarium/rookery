# rookery.accounts@1 {#rookery_accounts_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The accounts at the identity provider Rookery installed: list, invite, deactivate, reactivate, remove and start a password reset, for administrators.

- Version: 1.0.0
- Implemented by: rookery.accounts on node rookery, on a server whose identity provider Rookery installed
- Hash: `01b418a23c2ada65b65d6588082aa8cb6236f120e84a7fc914155acea2a7c065cc`
- Vectors: vectors/rookery.accounts@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Accounts {#rookery_accounts_v1_service_0_accounts}

The accounts at the identity provider, for administrators.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | [AccountQuery](#rookery_accounts_v1_accountquery) | [AccountPage](#rookery_accounts_v1_accountpage) | manage | unavailable | The provider's accounts, those who never signed in too. (idempotent) |
| 1 | `invite` | [Invite](#rookery_accounts_v1_invite) | [Invited](#rookery_accounts_v1_invited) | manage | invalid_argument, already_exists, unavailable | Adds a person at the provider. |
| 2 | `deactivate` | string | [Account](#rookery_accounts_v1_account) | manage | not_found, failed_precondition, unavailable | Stops an account from signing in. An administrator may not deactivate their own. (idempotent) |
| 3 | `reactivate` | string | [Account](#rookery_accounts_v1_account) | manage | not_found, failed_precondition, unavailable | Lets a deactivated account sign in again. (idempotent) |
| 4 | `remove` | string | unit | manage | not_found, failed_precondition, unavailable | Removes an account at the provider. An administrator may not remove their own. (idempotent) |
| 5 | `reset` | [PasswordReset](#rookery_accounts_v1_passwordreset) | [ResetStarted](#rookery_accounts_v1_resetstarted) | manage | invalid_argument, not_found, failed_precondition, unavailable | Starts a password reset. |

## Types {#rookery_accounts_v1_types}

### Cursor {#rookery_accounts_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### AccountState {#rookery_accounts_v1_accountstate}

enum 128. Where an account at the identity provider is. Readers treat values they don't know as inactive.

| Sigil | Value | |
|---|---|---|
| 128 | `active` | May sign in. |
| 129 | `inactive` | Deactivated: may not sign in. |
| 130 | `initial` | Invited, and has not set up a password yet. |
| 131 | `locked` | Locked by too many wrong passwords. |

### Account {#rookery_accounts_v1_account}

struct 129. A person or service account at the identity provider.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `subject` | string | Their id there, the subject of their tokens. |
| 1 | `name` | string | Their display name. |
| 2 | `login` | string | How they sign in, such as ada@example.com. |
| 3 | `email` | string, optional | Their email address. |
| 4 | `state` | [AccountState](#rookery_accounts_v1_accountstate) | Where the account is. |
| 5 | `machine` | bool | A service account, not a person. |

### AccountQuery {#rookery_accounts_v1_accountquery}

struct 130. Which accounts.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 1 | `after` | [Cursor](#rookery_accounts_v1_cursor), optional | Go on after this position, from next of the previous page. |

### AccountPage {#rookery_accounts_v1_accountpage}

struct 131. A page of accounts.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `accounts` | list&lt;[Account](#rookery_accounts_v1_account)> | The accounts. |
| 1 | `next` | [Cursor](#rookery_accounts_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### Invite {#rookery_accounts_v1_invite}

struct 132. A person to add.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `email` | string | Their email address, which is also how they sign in. |
| 1 | `name` | string | Their name. |
| 2 | `mail` | bool | Have the provider email the invitation; it needs mail set up there. Otherwise the answer holds a link to pass on. |

### Invited {#rookery_accounts_v1_invited}

struct 133. A person added.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `account` | [Account](#rookery_accounts_v1_account) | Their account. |
| 1 | `link` | string, optional | A one-time link that sets the account up, to pass on; absent when it was mailed. |

### PasswordReset {#rookery_accounts_v1_passwordreset}

struct 134. A password reset to start.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `subject` | string | The account. |
| 1 | `mail` | bool | Have the provider email the link. Otherwise the answer holds it. |

### ResetStarted {#rookery_accounts_v1_resetstarted}

struct 135. A password reset started.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `link` | string, optional | A one-time link that sets a new password, to pass on; absent when it was mailed. |
