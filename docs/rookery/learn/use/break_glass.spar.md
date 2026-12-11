# Break-glass {#break_glass}

Nothing in the normal path is the only way in.

| What fails | The way in |
| --- | --- |
| The hub | On the server, `rookery` talks to `rookery serve` over its local socket. The hub's bootstrap admin credential is a file there |
| The sign-in | The local socket works without a token |
| `rookery serve` | Hosts keep running, and terminals and files still go through the hub |
| A host's link or the firewall | SSH on port 22, which the firewall always lets in, and `rookery host rehome` from root on the host |
| SSH as well | The provider's console or rescue system, or `incus console` for a machine |

## The local socket {#the_local_socket}

On the server, root and the `rookery` account can call `rookery serve` at `/run/rookery/rookery.sock`. This works while the hub is down, and you don't need to sign in:

```bash
sudo rookery host list --local
```

## Check and repair {#check_and_repair}

```bash
sudo rookery server status
sudo rookery server doctor
journalctl -u rookery-hub -u rookery -n 100
```

`doctor` prints the command that fixes each problem it finds. Running `rookery server install` again puts back whatever is missing and changes nothing else.

## The firewall {#the_firewall}

The server's firewall lets SSH in from anywhere. A firewall that locks you out reverts by itself after 3 minutes unless it was confirmed. From the provider's console:

```bash
sudo rookery server firewall revert
```

## A host whose link is down {#a_host_whose_link_is_down}

A host that can't reach the hub stays running, and links again when it can. If it has lost its credential or its hub address, point it at the edge from root on the host, without enrolling again:

```bash
sudo rookery host rehome --hub https://hub.example.com:7443
```

Enrolling it again is the other way, with an invite over SSH or from its console:

```bash
rookery host invite dev-1
sudo rookery host join INVITE     # on the host
```

`journalctl -u rookeryd` on the host shows why it doesn't connect.

## Back up the server {#back_up_the_server}

```sh
rookery server backup --out rookery-backup.tar.gz           # from your machine, as an admin
sudo rookery server backup --local --out rookery-backup.tar.gz   # on the server, when the hub is down
```

The command writes the archive to the file you name with mode 0600. It refuses a file that exists. The server builds it from a consistent copy of its state, which it takes while it runs, so there is no need to stop anything. The command checks the archive's SHA-256 against the one the server gave.

What is in the archive:

- The database's dump: hosts, hub links, grants, jobs, secrets, audit, plugin records, people and their accounts, and the apps' data.
- Every blob.
- `secrets/seal.key`, which opens everything sealed in the state, and `secrets/hub-bootstrap`, the hub's bootstrap credential.
- `etc/server.json`, and `hub/selfsigned.key`, whose public key every client and host pins.
- `manifest.json`, first: the archive's format, the version that wrote it, the database's schema version and kind, and the SHA-256 of each file.

What isn't in it:

- Plugin folders, which Rookery rebuilds from its records.

The archive holds secrets. Keep it off the server, encrypted, and readable by as few people as possible.

Without `--out`, the backup stays in the server's backups folder, `/var/lib/rookery/backups`, also one that root makes there with `--local`. Through the hub, as an admin:

```sh
rookery server backup list                      # the backups folder, newest first
rookery server backup download NAME             # one of them, to a local file
rookery server backup upload rookery-backup.tar.gz   # a local one, into the folder
rookery server restore-here NAME --force        # restore it, over this server's hosts and users
```

`restore-here` is `restore_backup` of `rookery.server` with `keep_address`, and `--force` its `force`, so any client can restore a backup the server holds. It keeps the server's own address and refuses an install that holds hosts or users unless `--force` is given. It checks every file first, and puts the old files back if the server doesn't come up. On the server itself, `sudo rookery server restore ARCHIVE` does the same with a local file.

An upgrade keeps a dump of the database before it switches programs, and puts it back if it rolls back, so the old program doesn't meet a database that a newer one has changed.

## Secrets on the server {#secrets_on_the_server}

The generated secrets are in `/var/lib/rookery/secrets`, one file each, readable only by root or the `rookery` account. They include the hub's bootstrap credential, `hub-bootstrap`, and the key that seals secrets in the database, `seal.key`. `rookery server backup` takes the secrets the server needs with the database.
