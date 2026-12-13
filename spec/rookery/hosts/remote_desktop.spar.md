# Remote desktop and port forwards {#remote_desktop}

A workstation's desktop is reached through forwards over the hub, like every port of a host.

<rule id="declared_ports" refs="system.host_daemon">
<must>connect a forward only to a loopback port that a feature of the last successful apply declares, with its name, label and protocol, and list those ports</must>
</rule>

<rule id="forward_level" refs="system.hub">
<must>let a forward through for callers with `use` on the host</must>
</rule>

<rule id="workspace_ide" refs="system.host_daemon">
<when>the profile includes `workstation/ide`</when>
<must>build Sparrow's Theia workspace at the revision the plugin supplies and run it as the [agent account](#hosts.hosts.agent_account) on loopback. Open a folder under the agent's home, chosen in the profile. Keep the person's files and installed extensions on reapply. Declare the HTTP port `ide` for the same forward as the desktop</must>
<then>with `rookery forward studio ide` a person with use on studio can open the address it prints. The IDE's files, tools, language servers, terminals and extensions run on studio</then>
</rule>

<rule id="workspace_token" refs="system.host_daemon">
<must>generate a separate IDE token on each workstation at first start. Keep it in the agent's private file `~/.config/rookery/ide-token`, available through `Files.read`. Require it to sign in, even over loopback. Never put the token in an address, argument or log</must>
</rule>

<rule id="desktop_sessions" refs="system.host_daemon">
<must>give each remote desktop login as the [agent account](#hosts.hosts.agent_account) a session of its own that stays when the client leaves, with clipboard, resize and sound</must>
</rule>

<rule id="desktop_password" refs="system.host_daemon">
<must>make the remote desktop password on the host at apply, readable by the agent account, and check it against a hash only root reads, so the agent account keeps no login password</must>
</rule>

<rule id="vnc_password" refs="system.host_daemon">
<must>make the shared desktop's VNC password on the host at apply, in plain text in the agent's `~/.config/tigervnc/password`, readable by the agent account alone, beside the obfuscated copy TigerVNC reads, and let a caller with `use` on the host read it through `Files.read`, as the remote desktop password is read; and never write it to a log, a status line, a setting or the command line</must>
<rationale>a viewer in a frame needs the password to answer the server's challenge, and the person who may forward the port may read what guards it; the facet needs no method of its own for it</rationale>
</rule>

<rule id="native_clients" refs="system.command_line">
<must>open a local port for a host's remote desktop and start the system's RDP client on it, and forward any declared port when asked</must>
</rule>
