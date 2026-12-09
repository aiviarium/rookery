# Installing and upgrading {#install}

`magpie server install` sets a server up on Ubuntu 24.04 or later, run as root on that server or,
given `USER@ADDRESS`, over SSH from the client that holds the operator's key. It joins a hub
that exists, or sets up a plain Sparrow hub of its own.

| Mode        | How                                | The hub                                                                 |
| ----------- | ---------------------------------- | ----------------------------------------------------------------------- |
| Join        | `--hub LINK`, the default          | Someone else's. Its administrator defines the slice `magpie`, or hands the install a credential that may |
| Its own hub | `--own-hub`                        | A Sparrow hub from Sparrow's newest compatible release, which the install sets up and defines the slice in |

<term id="managed_database" aliases={["managed database"]}>
The Postgres the install runs in a container of its own for Magpie, unless the operator names a
database of their own.
</term>

<term id="light_install" aliases={["light mode", "light"]}>
An install for one machine: Magpie keeps its records in a SQLite database under the data directory,
`<data dir>/magpie.db`, and installs no database container.
</term>

<term id="backup_archive" aliases={["backup", "archive"]}>
One file, `magpie-backup-\<UTC time>.tar.gz`, in the server's backups folder, `<data dir>/backups/`:
a manifest, the database's dump, every blob and the sealing key.
</term>

<rule id="light_mode" refs="system.command_line">
<when>the operator installs with `--light`</when>
<must>use SQLite in a [light install](#node.install.light_install) and start no Postgres container, and let `magpie server status` say which database the server uses</must>
<then>a laptop, a desktop or a single machine runs Magpie without Docker or a database server</then>
</rule>

<rule id="repeatable" refs="system.command_line">
<must>give every step of the install a deadline and a message, and change nothing that's already set up when it runs again</must>
</rule>

<rule id="checked_downloads" refs="system.command_line">
<must>check every file it downloads, Magpie's own release, Sparrow's and Bun's, against the checksums their releases publish, and refuse one that doesn't match</must>
</rule>

<rule id="slice_at_install" refs="system.command_line">
<when>the hub has no slice `magpie` the controller key may manage</when>
<must>define the slice and the key's grant with a hub administrator's credential when the operator gives one, and otherwise stop with the JSON the hub's administrator adds, then run again</must>
</rule>

<rule id="sign_in_default" refs="system.command_line">
<must>turn on Magpie's [own sign-in](#node.accounts) by default with its own hub and off when joining one, let the operator choose either way or name another issuer instead, and with its own hub list Magpie's issuer among the hub's trusted issuers</must>
</rule>

<rule id="sign_in_on_joined_hub" refs="system.command_line">
<when>Magpie joins a hub with its own sign-in on</when>
<must>print the issuer entry the hub's administrator adds, since a hub reads its issuers when it starts</must>
</rule>

<rule id="live_documents_optional" refs="system.server">
<while>the runtime the replica needs is missing or the replica has stopped</while>
<must>serve records and lists as usual, answer the live methods of `magpie.documents` with `unavailable` saying why, restart the replica with a backoff of up to a minute, and warn in the server's status</must>
</rule>

<rule id="schema_newer_refused" refs="system.server">
<must>refuse to start on a database whose schema is newer than the program knows, saying both versions</must>
</rule>

<rule id="upgrade" refs="system.server">
<must>upgrade when `magpie.server` is asked to, from a client or the command line: fetch the release, check it, keep a dump of the [managed database](#node.install.managed_database) and the previous program, switch, and restore both when the new program doesn't report healthy</must>
<then>an operator upgrades without a shell on the server</then>
</rule>

<rule id="external_database_warned" refs="system.command_line">
<when>the database isn't the managed one</when>
<must>warn before an upgrade that a rollback can't restore the database</must>
</rule>

<rule id="no_server_shell" refs="system.command_line">
<must_not>need SSH, copying files or replacing them on the server for an upgrade or a rollback</must_not>
</rule>

<rule id="magpie_server_server_methods" refs="system.server">
<must>offer each `Server` method of `magpie.server` as its declaration gives it: `check_release` at `manage` reads the release source now, and answers what it found; `set_auto_upgrade` at `manage` turns upgrading the server by itself on or off; `status` at `use` answers the version the server runs, and what the last release check found; `upgrade` at `manage` upgrades the server to a release: fetches it, checks it against the release's SHA256SUMS and their signature, dumps the database when Magpie runs it, replaces the program keeping the one before, restarts and rolls back the program and the database if the new one does not come up healthy; `backup` at `manage` writes a [backup](#node.install.backup_archive) into the backups folder and answers its name, size and time; `backups` at `manage` answers them newest first; `restore` at `manage` puts one back; `download_backup` at `manage` sends one as a byte stream; `upload_backup` at `manage` keeps one from a byte stream</must>
</rule>

<rule id="install_over_ssh" refs="system.command_line">
<when>the install names a server as `USER@ADDRESS`</when>
<must>run from the client with the operator's SSH key: read the server's system and architecture, copy Magpie's release program for it over SSH after checking it against the release's SHA256SUMS and their signature, and run `magpie server install` there with the same answers, streaming its output; with `--plan`, print the steps and change nothing</must>
<then>an operator without a shell on the server installs Magpie from their own computer</then>
</rule>

<rule id="download_backup" refs="system.server">
<must>send a backup from the server's backups folder as a byte stream when `magpie.server` asks for it, naming the backup's record first, and refuse a name that is not one there</must>
</rule>

<rule id="upload_backup" refs="system.server">
<must>keep a backup from a byte stream in the server's backups folder, refusing a name that is there already or isn't `magpie-backup-\<UTC time>.tar.gz`, writing it as `<name>.part` and renaming it only when every byte it said arrived, and answer the backup it kept</must>
<then>a client moves a backup between servers without a shell</then>
</rule>

<rule id="backup" refs="system.command_line">
<must>write a whole server as one [archive](#node.install.backup_archive) with `magpie server backup`: `magpie-backup-\<yyyymmddThhmmssZ>.tar.gz` in `<data dir>/backups/`, the folder 0700 and the file 0600, or where `--out` names, and print its path and size</must>
<then>an operator keeps one file, and `magpie server restore` puts a server back from it</then>
</rule>

<rule id="backup_contents" refs="system.command_line">
<must>begin an archive with a `manifest.json` naming its format (1), the Magpie version that wrote it, the store's schema version, when it was made, and the database and blob store kinds, and then hold the database's dump, every blob and the sealing key</must>
<then>a restore reads the manifest first, and knows what the archive is before it changes anything</then>
</rule>

<rule id="restore" refs="system.command_line">
<must>read a restore's manifest first, refuse a format other than 1, refuse a schema newer than the program knows, and refuse an install that holds data already (an entity or a blob) without `--force`</must>
<then>an older archive restores and the migrations on start bring it up, while a newer one is refused before anything is replaced</then>
</rule>

<rule id="restore_sequence" refs="system.server">
<must>stop the server, put back the database, every blob and the sealing key (0600), start the server and wait until it answers healthy, and start it again when the restore fails</must>
<then>a restore leaves no server down</then>
</rule>

<rule id="backend_backup" refs="system.server">
<must>take the database's dump with the backend's own tool (Postgres's `pg_dump` custom format, or a SQLite copy) and read every blob through the [blob store](#system.blob_store)'s interface, streaming it rather than holding it all in memory</must>
<then>a filesystem and an S3-compatible store back up alike, and a large blob does not have to fit in memory</then>
</rule>

<rule id="backup_secrets" refs="system.command_line">
<must_not>write the sealing key, a database password or a blob's content to its output, its logs or a command line</must_not>
</rule>
