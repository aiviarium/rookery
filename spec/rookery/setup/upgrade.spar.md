# Upgrading the server {#upgrade}

The server upgrades itself from its release source, on a call from any client, and never
over SSH.

<rule id="release_source" refs="system.server">
<must>take releases from one release source: by default the GitHub releases of `aiviarium/rookery`, whose latest release is the newest, or another GitHub repository, or a mirror; a mirror holds a file `latest/latest` (or, in an older mirror, `latest`) with the newest tag and, for each tag, a folder of that name with the release's files, each as `rookery-<os>-<arch>`, a `SHA256SUMS` and a `release.json`</must>
</rule>

<rule id="release_check" refs="system.server">
<must>read the release source every 6 hours, and at once when `rookery.server` is asked to `checkRelease`, and keep with the newest tag, a link to its notes, when it was read and the problem if it could not be, so that every server sees the same answer, and say whether the newest release is newer than the version that runs, which a version that is not a release, such as `dev`, never is</must>
<then>`status` shows what is newer without reaching the source, and a source that doesn't answer is recorded and tried at the next time, not louder</then>
</rule>

<rule id="release_check_refused" refs="system.server">
<when>a `checkRelease` finds the release source does not answer</when>
<must>fail with `unavailable` and the reason</must>
</rule>

<rule id="upgrade_by_call" refs="system.server">
<must>upgrade itself when `rookery.server` is called to `upgrade`, which needs `manage`, as a job that follows the upgrade's log until the server restarts on the new program, and answer how it came out in `status`, as its last upgrade in one of the states `running`, `restarting`, `done`, `rolledBack` and `failed` (a reader that doesn't know a state counts it as `failed`)</must>
<then>an upgrade is a call, and needs no server shell</then>
</rule>

<rule id="upgrade_unit" refs="system.server">
<must>do the upgrade in a unit of its own, so that it goes on while the server restarts, and report in `status` whether the server has one, and fail an `upgrade` with `failed_precondition` and the command that fixes it when it has none or an upgrade is under way</must>
<rationale>the program that restarts can't be the one that waits to see whether the new program came up</rationale>
</rule>

<rule id="upgrade_version" refs="system.server">
<must>upgrade to the version the request names, an older one too so that it is a way back, and with none to the newest release, which has to be newer than the version that runs, reading the release source for it at once, and fail with `failed_precondition` when it is not</must>
</rule>

<rule id="upgrade_checked_program" refs="system.server">
<must>fetch the program for its own system from the release, check it against the release's `SHA256SUMS`, and check that it runs here and says the release's version, before it replaces anything</must>
<then>a program that is not the release is never run as the server</then>
</rule>

<rule id="upgrade_offered_programs" refs="system.server">
<must>replace with those of the release, checked the same way, the programs for other systems that it offers its hosts, and leave one the release has no program for as it is, saying so</must>
<then>hosts follow the server's version as they link</then>
</rule>

<rule id="upgrade_keeps_before" refs="system.server">
<must>keep, before it replaces anything, the program, `server.json`, the units and a dump of the [backend](#system.backend), `pg_dump`'s custom format for Postgres or a consistent copy for SQLite, that only the server's account can read, and replace nothing when one of them can't be kept</must>
<rationale>the new program may migrate the backend to a schema the old program refuses, and the backend holds sealed values and credentials</rationale>
</rule>

<rule id="upgrade_healthy" refs="system.server">
<must>bring the units in step with the new program, restart them, and wait up to 3 minutes for the units to be active and the server to say it runs the release and, where it leads, that it is linked to the hub</must>
</rule>

<rule id="upgrade_rolls_back" refs="system.server">
<when>the new program does not come up healthy</when>
<must>put back the program, `server.json` and the units it kept, stop the server and put back the backend's dump, restart, wait for the server to be healthy on the version before, and end as `rolledBack` with the cause, and when it can't be put back end as `failed`, saying where the kept files are and what to do by hand</must>
<then>an upgrade leaves a server that runs, and a store migration of the new program can't strand the old one</then>
</rule>

<rule id="auto_upgrade" refs="system.server">
<must>upgrade itself to a newer release it finds only when an admin turned that on with `setAutoUpgrade`, once per release, so that one that was tried and did not come up is not tried again until a newer one is out</must>
</rule>

<rule id="upgrade_preflight" refs="system.server">
<must>before it starts an upgrade, read the `release.json` of the target release from the release source, checked against the release's `SHA256SUMS`, check every installed plugin's `requires` against what that manifest provides, as [the release manifest](#sparrow.compat.manifest) says: `requires.rookery` against `rookery.plugin-api`, and each of `requires.capabilities` against `rookery.capability.<name>`</must>
<then>an upgrade doesn't stop a plugin from working without telling anyone</then>
</rule>

<rule id="upgrade_blockers" refs="system.server">
<when>the pre-flight finds a plugin that would stop working</when>
<must>refuse the `upgrade` with `failed_precondition`, naming the plugin, the version it has, what it needs and the target release, unless the request sets `force`, and with `force` go ahead</must>
</rule>

<rule id="manifest_missing" refs="system.server">
<when>the target release has no `release.json`, or one that doesn't satisfy its format</when>
<must>count that as a blocker that says the installed plugins can't be checked against that release, and let `force` go ahead as it does for any other</must>
</rule>

<rule id="blockers_worded" refs="system.server">
<must>word a blocker as `Rookery {target} has plugin API {api}, and the installed plugin {id} {version} needs {range}: it would stop working. Update the plugin's source first, or upgrade with force.`, for a capability as `Rookery {target} has plugin API {api}, and the installed plugin {id} {version} needs capability {name}, which Rookery {target} drops: it would stop working. Update the plugin's source first, or upgrade with force.`; with the placeholders replaced and nothing else changed</must>
</rule>

<rule id="blockers_shown" refs="system.server">
<must>carry the blockers of the newest release in the release check the server's `status` and `checkRelease` answer, as `blockers`, found when the release is checked, so that a client shows them before anyone asks for an upgrade, and print them in the command line's `server status` and `server upgrade`</must>
</rule>

<rule id="rookery_server_server_methods" refs="system.server">
<must>offer `backup` of `rookery.server` as its declaration gives it: at `manage`, it writes a [backup](#setup.backup.backup_archive) into the server's backups folder and answers its name, size and time</must>
</rule>

<rule id="rookery_server_server_methods_backups" refs="system.server">
<must>offer `backups` of `rookery.server` as its declaration gives it: at `manage`, it answers the backups in the server's backups folder, newest first</must>
</rule>

<rule id="rookery_server_server_methods_download_backup" refs="system.server">
<must>offer `download_backup` of `rookery.server` as its declaration gives it: at `manage`, it answers one backup's bytes as a byte stream</must>
</rule>

<rule id="rookery_server_server_methods_move" refs="system.server">
<must>offer `move` of `rookery.server` as its declaration gives it: at `manage`, it tells every connected host the new hub address, with the current one as its fallback, and names the hosts it could not reach</must>
</rule>

<rule id="rookery_server_server_methods_restore" refs="system.server">
<must>offer `restore` of `rookery.server` as its declaration gives it: at `manage`, it restores a backup from the server's backups folder as a job</must>
</rule>

<rule id="rookery_server_server_methods_restore_here" refs="system.server">
<must>offer `restore_here` of `rookery.server` as its declaration gives it: at `manage`, it restores one the same way while keeping this machine's own address, for a server moved here from another address</must>
</rule>

<rule id="rookery_server_server_methods_restore_backup" refs="system.server">
<must>offer `restore_backup` of `rookery.server` as its declaration gives it: at `manage`, it restores one the same way, keeping this machine's own address when `keep_address` is set, and over an install that holds hosts or users when `force` is set</must>
<rationale>a restore over the server's own hosts, such as going back to last night's backup, is forced, and needs no shell on the server</rationale>
</rule>

<rule id="rookery_server_server_methods_set_auto_upgrade" refs="system.server">
<must>offer `set_auto_upgrade` of `rookery.server` as its declaration gives it: at `manage`, it turns upgrading the server by itself on or off</must>
</rule>

<rule id="rookery_server_server_methods_set_edge_address" refs="system.server">
<must>offer `set_edge_address` of `rookery.server` as its declaration gives it: at `manage`, it takes an `address`, sets the edge address to it and serves the edge as an install with `--edge-address` does</must>
</rule>

<rule id="rookery_server_server_methods_upload_backup" refs="system.server">
<must>offer `upload_backup` of `rookery.server` as its declaration gives it: at `manage`, it keeps a backup from a byte stream</must>
</rule>

<rule id="no_earlier_store" refs="system.server">
<must>refuse to start on a data directory that holds `serve/rookery.db`, the store of a release before the one backend, and refuse to restore a backup that holds it, each saying to install the server afresh and enrol its hosts again</must>
<rationale>no release kept the one backend before, so there is nothing to carry over, and no release of this line runs the earlier store, so an upgrade needs no check of its own</rationale>
</rule>
