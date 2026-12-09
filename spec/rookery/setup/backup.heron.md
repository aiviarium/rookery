# Backups and moving the server {#backup}

A backup is the whole of a server that cannot be rebuilt, and restoring one puts it back on
a machine that runs the same release or a later one.

<rule id="backup_holds_identity" refs="system.server">
<must>include in a server backup its state, which holds the embedded issuer's accounts and sealed keys, and the files its sealed values need, listed with their checksums, and leave out plugin folders and web builds</must>
</rule>

<rule id="backup_relay" refs="system.server">
<must>include in a server backup the address, pin and credential of its relay, if it has one, sealed like the backup's other secrets</must>
</rule>

<rule id="backup_docker_credentials" refs="system.server">
<when>the server runs as a Docker project</when>
<must>include in its backup the credentials its services read at start, sealed like the backup's other secrets and listed in its manifest, and write them back with their owner and mode before those services start again on a restore</must>
<then>a backup restored onto another project brings every service up</then>
</rule>

<rule id="server_restore" refs="system.server">
<must>restore a server backup only after checking every file against its manifest, and refuse one from a newer release and, unless forced, an install that already holds hosts or users</must>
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
