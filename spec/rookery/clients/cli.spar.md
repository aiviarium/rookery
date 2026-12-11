# The command line {#cli}

<rule id="addressing" refs="system.command_line">
<must>name hosts by name or [id](#topology.host_id), features as `PLUGIN/FEATURE`, and actions as `PLUGIN/FEATURE.ACTION` with `K=V` arguments, as `rookery run anvil backup/restic.snapshot`, and stream an action's output</must>
</rule>

<rule id="typed_arguments" refs="system.command_line">
<must>read `K=V` arguments against the struct type they are for, from the peer's schema or the stored definition, and let the server fill defaults and check the whole value</must>
</rule>

<rule id="secrets_not_in_arguments" refs="system.command_line">
<must>take the value of a secret configuration field from standard input, a line for each secret, or from a prompt without echo, refuse it as an argument, and show a profile's secrets by name as set, never by value</must>
</rule>

<rule id="json_from_schema" refs="system.command_line">
<must>derive `--json` output from the schema by field names, and print a shape of its own only for output no schema describes</must>
</rule>

<rule id="host_side_linux" refs="system.command_line">
<must>run on Linux, macOS and Windows, with the commands that set up or run on a host itself on Linux only</must>
</rule>

<rule id="flags_after_words" refs="system.command_line">
<must>read a command's flags before or after its words, as its usage line shows them, so that `forward HOST NAME --listen ADDR` listens where it is told to</must>
</rule>

<rule id="user_role" refs="system.command_line">
<must>set an account's role with `user role ACCOUNT ROLE`, through `rookery.accounts` `set_role`</must>
</rule>

<rule id="host_quarantined" refs="system.command_line">
<when>a host has quarantined facets</when>
<must>show each quarantined facet and its reason in `rookery host list` and `rookery host status`, including `--json`</must>
</rule>

<rule id="local_flag" refs="system.command_line">
<must>take `--local` on `host list` and `host invite`; `user list`, `user invite`, `user deactivate`, `user reactivate`, `user remove`, `user role` and `user reset`; `server check`, `server auto-upgrade`, `server backup`, `server backup upload`, `server backup download`, `server backup list`, `server restore-here` and `server move`; `apply`, `rollout`, `job watch`, `profile show`, `profile history`, `profile restore`, `profile set` and `profile features`, and reach the server's local socket with it instead of the hub, as `rookery --local` does for any command</must>
</rule>

<rule id="health_local" refs="system.command_line">
<when>`rookery health` runs through the local socket</when>
<must>say it does not read the hosts' terminal holders, which are facets of the hosts that the socket's session does not list, and show none of them as failed</must>
</rule>
