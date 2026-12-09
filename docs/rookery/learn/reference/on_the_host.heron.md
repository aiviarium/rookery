# On the host {#on_the_host}

## On the server {#on_the_server}

| Path | Holds |
| --- | --- |
| `/usr/local/bin/rookery` | The program |
| `/usr/lib/rookery/bun` | Bun, for the extension host |
| `/etc/rookery/server.json` | Configures `rookery serve` and, in `hub`, the hub. It holds the data directory, the seal key's file, the `hooks` listener, and the hub's listeners, names and OpenID settings. `rookery` on the server derives its client config from it |
| `/etc/rookery/server.json` | Configures `rookery serve` and, in `hub`, the hub. It holds the data directory, the seal key's file, the mesh, the `hooks` listener, and the hub's listeners, names and OpenID settings. `rookery` on the server derives its client config from it |
| `/etc/rookery/ca.pem` | Rookery's own CA, which signs the sign-in pages' certificate |
| `/etc/rookery/firewall.nft` | The firewall's rules |
| `/var/lib/rookery/secrets/` | Every generated secret, one file each, readable by root or `rookery` |
| `/var/lib/rookery/hub/` | The hub's data, with its pin and the web modules it serves in `modules/` |
| `/var/lib/rookery/serve/` | `rookery serve`'s state: blobs, the extension host's state and installed plugins |
| `/var/lib/rookery/serve/` | `rookery serve`'s state: blobs and installed plugins |
| `/var/lib/rookery/mesh/` | The blocklist `rookery serve` writes and Nebula reloads |
| `/run/rookery/rookery.sock` | The local socket, for root and `rookery` ([Break-glass](#learn.use.break_glass)) |

| Unit or container | Runs |
| --- | --- |
| `rookery-hub.service` | `rookery hub`, as `rookery` |
| `rookery-serve.service` | `rookery serve`, as `rookery` |
| `rookery-firewall.service` | Loads the firewall at boot |
| `rookery-postgres` | Postgres on `127.0.0.1:5433` |
| `rookery-zitadel`, `rookery-login`, `rookery-proxy` | Zitadel, its login pages, and the TLS proxy in front at the edge's identity name |

## On every host {#on_every_host}

| Path | Holds |
| --- | --- |
| `/usr/local/bin/rookery` | The program |
| `/usr/local/bin/box` | A link to it, as [`box`](#learn.reference.box) |
| `/etc/rookery/host.json` | The host's id and name, and the hub's address and pin |
| `/etc/rookery/host.credential` | The link credential rookeryd dials in with |
| `/etc/rookery/guides/` | The guides of the applied features, for agents |
| `/var/lib/rookeryd/` | rookeryd's own state. `record.json` has the agent's and the operator's accounts, the last apply, and the type, features and offers of the last one that succeeded. Each apply runs in a folder under `apply/` |
| `/run/rookeryd/rookeryd.sock` | rookeryd's socket, for `box` |

| Unit | Runs |
| --- | --- |
| `rookeryd.service` | `rookery hostd`, rookeryd, as root |

## Accounts and files {#accounts_and_files}

Methods at level `use` act as the agent account, `agent` until a workstation's apply names another, or the account `rookery host add` logged in as. A workstation's apply also names the operator, the account people log in as. The file methods write only in the agent's home, and read anywhere the agent account may: they offer `/`, the folders in `/home` and the mounts as roots to start from. Programs run as the agent go through `/usr/local/bin/agent-env` when it exists.

## On a workstation {#on_a_workstation}

The role makes the agent's and the operator's accounts, `agent` and `ops` by default, and these folders for the agent:

| Path | For |
| --- | --- |
| `/srv/agent/workspaces` | Projects |
| `/srv/agent/artifacts` | Output, such as screenshots |
| `/srv/agent/shared` | Files to share |
