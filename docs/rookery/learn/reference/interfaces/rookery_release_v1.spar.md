# rookery.release@1 {#rookery_release_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

The rookery program the server runs, for each system it holds, which hosts fetch to update their rookeryd, and whether they do so as they link.

- Version: 1.0.0
- Implemented by: rookery.release on node rookery
- Hash: `01d58bab9499b768f273d7d588d6f08ab812da967220ae72d921819497a6eb028e`
- Vectors: vectors/rookery.release@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Release {#rookery_release_v1_service_0_release}

The server's rookery program.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `current` | unit | [Release](#rookery_release_v1_release) | use |  | The version and the programs the server offers. (idempotent) |
| 1 | `download` | [DownloadRequest](#rookery_release_v1_downloadrequest) | [Download](#rookery_release_v1_download) | use | not_found | The program for one system as a byte stream. Check it against its sha256 before running it. (idempotent) |
| 2 | `setAutoUpdate` | bool | [Release](#rookery_release_v1_release) | manage |  | Turns updating hosts as they link on or off. |

## Types {#rookery_release_v1_types}

### Build {#rookery_release_v1_build}

struct 128. The program for one system.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `os` | string | The operating system, such as linux. |
| 1 | `arch` | string | The architecture, such as amd64 or arm64. |
| 2 | `sha256` | bytes | The SHA-256 of the program. |
| 3 | `size` | uint | Its size in bytes. |

### Release {#rookery_release_v1_release}

struct 129. What the server offers.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `version` | string | The version of the server's rookery, such as 0.9.0, or dev. |
| 1 | `builds` | list&lt;[Build](#rookery_release_v1_build)> | The programs it holds, one per system. Its own system's always; others when they are installed beside it. |
| 2 | `autoUpdate` | bool | Whether hosts are updated to it as they link. |

### DownloadRequest {#rookery_release_v1_downloadrequest}

struct 130. The program for a system.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `os` | string | The operating system, such as linux. |
| 1 | `arch` | string | The architecture, such as amd64. |

### Download {#rookery_release_v1_download}

struct 131. A program, as a byte stream.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `build` | [Build](#rookery_release_v1_build) | Which program it is. |
| 1 | `data` | bytes stream | Its bytes. |
