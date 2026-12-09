# An earlier release's mesh {#mesh_leftovers}

Earlier releases of Rookery linked hosts to the hub over a Nebula mesh. This release runs no
mesh, and removes what an earlier release left on a server, a host or a person's machine.

<rule id="server_leftovers" refs="system.server">
<when>it starts and finds a mesh that an earlier release set up</when>
<must>stop it, remove its daemon, its certificate authorities, certificates and keys, its names and its firewall rules, and report in `problems` that a host which hadn't moved links again once root on it runs `rookery host rehome`</must>
</rule>

<rule id="upgrade_waits_for_mesh_hosts" refs="system.server">
<while>a host is still on an earlier release's mesh, not moved to a direct link</while>
<must>report it in `Server.upgrade` and `checkRelease`, for a release that runs no mesh, as a release blocker naming those hosts, as [the upgrade's plugin blockers](#setup.upgrade) are, so that the upgrade is refused without `force`</must>
<then>no host is stranded, and the operator never needs a shell on the server</then>
</rule>

<rule id="host_leftovers" refs="system.host_daemon">
<when>it runs and finds a mesh daemon that an earlier release installed</when>
<must>stop it and remove it with its certificate, its key and the names it added to the host's name lookup</must>
</rule>

<rule id="person_mesh_removed" refs="system.command_line">
<must>reach the hub on its edge only, remove the mesh key, certificate and settings an earlier release kept for a person, and say how to remove a mesh service an earlier release installed on the system</must>
</rule>

<rule id="late_host" refs="system.host_daemon">
<when>its daemon still tries to link over a mesh that was removed</when>
<must>link again once root on the host points it at the edge's hub URL with `rookery host rehome`, as [host_rehome](#setup.backup) allows, without enrolling again</must>
</rule>

<rule id="restore_without_mesh" refs="system.server">
<must>restore a backup taken while the server had a mesh, leaving out the mesh's certificate authorities and keys, and give every restored file its owner and mode as this release keeps them, the relay pairing among them</must>
</rule>
