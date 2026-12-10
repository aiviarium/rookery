# Backups and moving the server {#backup}

A backup is the whole of a server that cannot be rebuilt, and restoring one puts it back on
a machine that runs the same release or a later one.

<term id="backup_archive" aliases={["backup", "archive"]}>
One file, `rookery-backup-\<UTC time>.tar.gz`, in the server's backups folder: a manifest, the
[backend](#system.backend)'s dump, every blob, the sealing key and the files the server's
sealed values need.
</term>

<rule id="backup_holds_identity" refs="system.server">
<must>include in a server backup the backend's dump, which holds the embedded issuer's accounts and sealed keys, every blob, the sealing key and the files its sealed values need, listed with their checksums, and leave out plugin folders</must>
</rule>

<rule id="backup_contents" refs="system.server">
<must>begin an [archive](#setup.backup.backup_archive) with a `manifest.json` naming its format (1), the Rookery version that wrote it, the backend's schema version, when it was made, and the backend and blob store kinds</must>
<then>a restore reads the manifest first, and knows what the archive is before it changes anything</then>
</rule>

<rule id="backend_backup" refs="system.server">
<must>take the backend's dump with the backend's own tool, `pg_dump`'s custom format for Postgres or a consistent copy for SQLite, and read every blob through the [blob store](#system.blob_store)'s interface, streaming it rather than holding it in memory</must>
</rule>

<rule id="backup_secrets" refs="system.server">
<must_not>write the sealing key, a database password or a blob's content to its output, its logs or a command line</must_not>
</rule>

<rule id="backup_relay" refs="system.server">
<must>include in a server backup the address, pin and credential of its relay, if it has one, sealed like the backup's other secrets</must>
</rule>

<rule id="backup_docker_credentials" refs="system.server">
<when>the server runs as a Docker project</when>
<must>include in its backup the credentials its services read at start, sealed like the backup's other secrets and listed in its manifest, and write them back with their owner and mode before those services start again on a restore</must>
<then>a backup restored onto another project brings every service up</then>
</rule>

<rule id="backups_folder_owner" refs="system.server">
<must>give every backup in the server's backups folder, and the folder, to the account rookery serve runs as, also one that root writes there, so that the server lists, sends and restores it</must>
</rule>

<rule id="server_restore" refs="system.server">
<must>restore a server backup only after checking every file against its manifest, and refuse a manifest format other than 1, one from a newer release and, unless forced, an install that already holds hosts or users</must>
</rule>

<rule id="restore_sequence" refs="system.server">
<must>stop the server while its files and state go back, and put the previous files back if the restored server doesn't come up healthy</must>
</rule>

<rule id="server_move" refs="system.server">
<must>tell every connected host a new hub address with the current one as a fallback when the server moves, name the hosts it couldn't reach, and drop the fallback once a host connects to the new address</must>
</rule>

<rule id="host_rehome" refs="system.host_daemon">
<must>let root on a host point it at another hub address without enrolling again</must>
</rule>
