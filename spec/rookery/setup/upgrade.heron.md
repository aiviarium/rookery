# Upgrading the server {#upgrade}

The server upgrades itself from its release source, on a call from any client, and never
over SSH.

<rule id="release_source" refs="system.server">
<must>take releases from one release source: by default Aiviarium's Forgejo package `https://forge.helight.dev/api/packages/aiviarium/generic/rookery`, or a GitHub repository, whose latest release is the newest, or another mirror; a mirror, Forgejo's included, holds a file `latest/latest` (or, in an older mirror, `latest`) with the newest tag and, for each tag, a folder of that name with the release's files, each as `rookery-<os>-<arch>`, a `SHA256SUMS` and a `release.json`</must>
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
<must>keep, before it replaces anything, the program, `server.json`, the units and, when the server has a state, a consistent snapshot of it that only the server's account can read, and replace nothing when one of them can't be kept</must>
<rationale>the new program may migrate the state to a schema the old program refuses, and the state holds sealed values and credentials</rationale>
</rule>

<rule id="upgrade_healthy" refs="system.server">
<must>bring the units in step with the new program, restart them, and wait up to 3 minutes for the units to be active and the server to say it runs the release and, where it leads, that it is linked to the hub</must>
</rule>

<rule id="upgrade_rolls_back" refs="system.server">
<when>the new program does not come up healthy</when>
<must>put back the program, `server.json` and the units it kept, stop the server and put back the state snapshot, if it kept one, restart, wait for the server to be healthy on the version before, and end as `rolledBack` with the cause, and when it can't be put back end as `failed`, saying where the kept files are and what to do by hand</must>
<then>an upgrade leaves a server that runs, and a store migration of the new program can't strand the old one</then>
</rule>

<rule id="auto_upgrade" refs="system.server">
<must>upgrade itself to a newer release it finds only when an admin turned that on with `setAutoUpgrade`, once per release, so that one that was tried and did not come up is not tried again until a newer one is out</must>
</rule>

<rule id="upgrade_web_follow" refs="system.server">
<when>the server has a web source and the upgrade request does not set `web` to false</when>
<must>leave a marker for the web build before it restarts, saying the release to run it on and who asked, and when the new server runs that release, fetch the web source and switch the hub to it as `check` and `accept` do, in the background, and say how that went in `status` and, when it failed, in `problems`, removing the marker either way</must>
<then>one admin step upgrades the server and its client web build, and a web build whose checksum does not match the source's changes nothing</then>
</rule>

<rule id="upgrade_web_optout" refs="system.server">
<must>take the web build along only when a web source is set and the request's `web` is not false, so that `rookery server upgrade --no-web` upgrades the server alone</must>
</rule>

<rule id="server_status_web" refs="system.server">
<must>answer in `status` the web build the hub serves, its source, the candidate waiting to be accepted, when the web build last followed the server's upgrade and why it failed when it did, and print a `Web build` line in the command line's `server status` with the serving build, its source and the last follow's error</must>
</rule>

<rule id="upgrade_preflight" refs="system.server">
<must>before it starts an upgrade, read the `release.json` of the target release from the release source, checked against the release's `SHA256SUMS`, check every installed plugin's `requires` against what that manifest provides, as [the release manifest](#sparrow.compat.manifest) says: `requires.rookery` against `rookery.plugin-api`, and each of `requires.capabilities` against `rookery.capability.<name>`, and, when that manifest provides no `rookery.mesh`, so the target release runs no mesh, check beside the plugins the hosts that still link over a mesh, as [an earlier release's mesh](#network.mesh_leftovers) says</must>
<then>an upgrade doesn't stop a plugin from working, or strand a host on an earlier release's mesh, without telling anyone</then>
</rule>

<rule id="upgrade_blockers" refs="system.server">
<when>the pre-flight finds a plugin that would stop working, or a host still on an earlier release's mesh</when>
<must>refuse the `upgrade` with `failed_precondition`, naming the plugin, the version it has, what it needs and the target release, or each host still on the mesh and the target release, unless the request sets `force`, and with `force` go ahead</must>
</rule>

<rule id="manifest_missing" refs="system.server">
<when>the target release has no `release.json`, or one that doesn't satisfy its format</when>
<must>count that as a blocker that says the installed plugins and the hosts on the mesh can't be checked against that release, and let `force` go ahead as it does for any other</must>
</rule>

<rule id="blockers_worded" refs="system.server">
<must>word a blocker as `Rookery {target} has plugin API {api}, and the installed plugin {id} {version} needs {range}: it would stop working. Update the plugin's source first, or upgrade with force.`, for a capability as `Rookery {target} has plugin API {api}, and the installed plugin {id} {version} needs capability {name}, which Rookery {target} drops: it would stop working. Update the plugin's source first, or upgrade with force.`, and for hosts still on an earlier release's mesh as `Rookery {target} runs no mesh, and these hosts still link over it: {hosts}. Each moves to a direct link by itself once it is online. Bring them online first, or upgrade with force.`, with the placeholders replaced and nothing else changed</must>
</rule>

<rule id="blockers_shown" refs="system.server">
<must>carry the blockers of the newest release in the release check the server's `status` and `checkRelease` answer, as `blockers`, found when the release is checked, so that a client shows them before anyone asks for an upgrade, and print them in the command line's `server status` and `server upgrade`</must>
</rule>

<rule id="web_source" refs="system.server">
<must>keep the web build the hub serves, through `rookery.web`, as a tar.gz archive with an `index.html` at its top or in the one folder that holds everything, fetched from a web source by `check`, or taken by `upload`, and unpacked into a version of its own, named by the first 12 hex digits of the archive's SHA-256, that the hub is switched to in one step</must>
<then>the hub never serves a half-written build, and the build before is one `use` away</then>
</rule>

<rule id="web_source_checked" refs="system.server">
<must>fetch a web source over https, or over http only with a checksum, check the archive against the source's `sha256`, or the one in the file `sha256Url` names, by default the address with `.sha256` added when that exists, refuse one that does not match, and say in the candidate whether it was checked against a checksum</must>
</rule>

<rule id="web_accept" refs="system.server">
<must>serve nothing of a source's candidate until an admin accepts the digest the last check showed, and take an `upload` as the admin's acceptance</must>
</rule>

<rule id="web_archive_limits" refs="system.server">
<must>refuse whole an archive that is over its limits, or holds a link, a device, a name that leaves the build's folder or no `index.html`, and keep the current build and the 4 before it</must>
</rule>

<rule id="web_dir_wins" refs="system.server">
<when>the hub is configured to serve a folder of its own</when>
<must>serve that folder, keep the versions and say in `status` which folder it is</must>
</rule>

<rule id="rookery_server_server_methods" refs="system.server">
<must>offer `backup` of `rookery.server` as its declaration gives it: at `manage`, it answers a consistent copy of Rookery's state as a byte stream, with the embedded issuer's accounts and the files its sealed values need</must>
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

<rule id="rookery_server_server_methods_set_auto_upgrade" refs="system.server">
<must>offer `set_auto_upgrade` of `rookery.server` as its declaration gives it: at `manage`, it turns upgrading the server by itself on or off</must>
</rule>

<rule id="rookery_server_server_methods_set_edge_address" refs="system.server">
<must>offer `set_edge_address` of `rookery.server` as its declaration gives it: at `manage`, it takes an `address`, sets the edge address to it and serves the edge as an install with `--edge-address` does</must>
</rule>

<rule id="rookery_server_server_methods_upload_backup" refs="system.server">
<must>offer `upload_backup` of `rookery.server` as its declaration gives it: at `manage`, it keeps a backup from a byte stream</must>
</rule>

<rule id="rookery_web_web_methods" refs="system.server">
<must>offer each `Web` method of `rookery.web` as its declaration gives it: `accept` at `manage` unpacks the candidate with that digest as a new version and switches the hub to it, in one step; `status` at `use` answers the source, the candidate, the version the hub serves and the ones the server keeps</must>
</rule>
