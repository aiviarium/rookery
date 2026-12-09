# rookery.web@1 {#rookery_web_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The web build the hub serves in a browser: a source it is fetched from, which an admin checks and accepts, or an upload, kept in versions and switched atomically.

- Version: 1.0.0
- Implemented by: rookery.web on node rookery
- Hash: `01645aec09feef9bb90234c9e63409e8358824df8309e12078699d0e1d5aa0a6da`
- Vectors: vectors/rookery.web@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Web {#rookery_web_v1_service_0_web}

The web build.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `status` | unit | [WebInfo](#rookery_web_v1_webinfo) | use |  | The source, the candidate, the version the hub serves and the ones the server keeps. (idempotent) |
| 1 | `setSource` | [WebSource](#rookery_web_v1_websource) | [WebInfo](#rookery_web_v1_webinfo) | manage | invalid_argument | Sets the web source, replacing the one there. Fetches nothing: check does. |
| 2 | `removeSource` | unit | [WebInfo](#rookery_web_v1_webinfo) | manage |  | Removes the web source and its candidate. The versions stay. (idempotent) |
| 3 | `check` | unit | [WebInfo](#rookery_web_v1_webinfo) | manage | resource_exhausted, failed_precondition, unavailable, data_loss | Fetches the source's archive, checks it against the source's checksum and keeps it as the candidate. It serves nothing yet. |
| 4 | `accept` | [WebAccept](#rookery_web_v1_webaccept) | [WebInfo](#rookery_web_v1_webinfo) | manage | invalid_argument, not_found, failed_precondition | Unpacks the candidate with that digest as a new version and switches the hub to it, in one step. |
| 5 | `upload` | [WebUpload](#rookery_web_v1_webupload) | [WebInfo](#rookery_web_v1_webinfo) | manage | invalid_argument, resource_exhausted, data_loss | Unpacks an archive from a byte stream as a new version and switches the hub to it. The upload is the admin's acceptance. |
| 6 | `use` | [WebUse](#rookery_web_v1_webuse) | [WebInfo](#rookery_web_v1_webinfo) | manage | not_found | Switches the hub to a version the server keeps, such as the one before. (idempotent) |

## Types {#rookery_web_v1_types}

### Principal {#rookery_web_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### WebSource {#rookery_web_v1_websource}

struct 128. Where a web build is fetched from.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `url` | string | The address of a tar.gz archive of the build, with an index.html at its top, or in the one folder that holds everything. https, or http with a checksum. |
| 1 | `sha256` | string, optional | The archive's SHA-256 in hex. A fetch that does not match is refused. |
| 2 | `sha256Url` | string, optional | The address of a file that holds the SHA-256, either the bare hex or a line of sha256sum's output. Used when sha256 is not given. Default: the url with .sha256 added, when that exists. |

### WebVersion {#rookery_web_v1_webversion}

struct 129. A build the server keeps.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id: the first twelve hex digits of its digest. |
| 1 | `digest` | string | The SHA-256 of its archive, in hex. |
| 2 | `size` | uint | The archive's size in bytes. |
| 3 | `files` | uint | How many files it holds. |
| 4 | `bytes` | uint | Their size together. |
| 5 | `at` | timestamp | When it was unpacked. |
| 6 | `by` | [Principal](#rookery_web_v1_principal), optional | Who put it there. |
| 7 | `origin` | string, optional | Where it came from: the source's address, or upload. |

### WebCandidate {#rookery_web_v1_webcandidate}

struct 130. What the last check fetched from the source and nobody accepted yet.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `digest` | string | Its SHA-256 in hex. |
| 1 | `size` | uint | Its size in bytes. |
| 2 | `checkedAt` | timestamp | When it was fetched. |
| 3 | `verified` | bool | Whether it matched a checksum the source gives. A candidate that is not verified is only what the address answered: accept it only if you know its digest. |
| 4 | `current` | bool | Whether it is the build the hub serves already. |

### WebInfo {#rookery_web_v1_webinfo}

struct 131. The web build and where it comes from.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [WebSource](#rookery_web_v1_websource), optional | The web source, when one is set. |
| 1 | `candidate` | [WebCandidate](#rookery_web_v1_webcandidate), optional | What the last check fetched, until it is accepted or another check replaces it. |
| 2 | `current` | string, optional | The id of the version the hub serves. Absent before the first. |
| 3 | `versions` | list&lt;[WebVersion](#rookery_web_v1_webversion)> | The versions the server keeps, the newest first. |
| 4 | `webDir` | string, optional | The folder that server.json's hub.webDir names. When it is set the hub serves that folder, and the versions here are kept but not served. |

### WebUpload {#rookery_web_v1_webupload}

struct 132. A web build to put on the hub.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `sha256` | string, optional | The archive's SHA-256 in hex, checked when it has arrived. |
| 1 | `size` | uint, optional | Its size in bytes, when known, so one over the limit is refused before it is sent. |
| 2 | `data` | bytes stream | The tar.gz archive of the build. |

### WebAccept {#rookery_web_v1_webaccept}

struct 133. A candidate to accept.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `digest` | string | The candidate's digest, as the last check showed it. |

### WebUse {#rookery_web_v1_webuse}

struct 134. A kept version to serve.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id. |
