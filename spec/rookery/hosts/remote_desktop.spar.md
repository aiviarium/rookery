# Remote desktop and port forwards {#remote_desktop}

A workstation's desktop is reached through forwards over the hub, like every port of a host.

<rule id="declared_ports" refs="system.host_daemon">
<must>connect a forward only to a loopback port that a feature of the last successful apply declares, with its name, label and protocol, and list those ports</must>
</rule>

<rule id="forward_level" refs="system.hub">
<must>let a forward through for callers with `use` on the host</must>
</rule>

<rule id="desktop_sessions" refs="system.host_daemon">
<must>give each remote desktop login as the [agent account](#hosts.hosts.agent_account) a session of its own that stays when the client leaves, with clipboard, resize and sound</must>
</rule>

<rule id="desktop_password" refs="system.host_daemon">
<must>make the remote desktop password on the host at apply, readable by the agent account, and check it against a hash only root reads, so the agent account keeps no login password</must>
</rule>

<rule id="native_clients" refs="system.command_line">
<must>open a local port for a host's remote desktop and start the system's RDP client on it, and forward any declared port when asked</must>
</rule>
