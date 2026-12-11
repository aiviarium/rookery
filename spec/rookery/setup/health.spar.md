# Health {#health}

A server says what went wrong on it through calls, so that finding a fault needs no server
shell.

<rule id="server_problems" refs="system.server">
<must>keep the last 200 warnings and errors the server logged since it started, each with when, its level `warn` or `error`, its message and its attributes, and answer them newest first when `rookery.server` is asked for `problems`, which needs `manage`</must>
<then>an admin reads why the server misbehaves from any client</then>
</rule>

<rule id="problems_redacted" refs="system.server">
<must>keep no secret in a problem: replace the value of an attribute that holds a secret, such as a token, a password or a key, before the problem is kept</must>
</rule>

<rule id="server_health" refs="system.server">
<must>answer `health` of `rookery.server` to an admin with what the server can read of itself that an admin acts on, as findings with a level of error or warning, a subject and a message, errors first: hosts that are offline or have quarantined facets, a failed or rolled-back upgrade, a release check that failed, a plugin that failed, a relay that is down, the last failed jobs and the server's logged errors; and answer permission denied to anyone else</must>
<then>a client that is not the command line lists what is wrong with an installation from one call</then>
</rule>

<rule id="health_command" refs="system.command_line">
<must>answer `rookery health` with the findings of `health` of `rookery.server`, adding those that need a call to each host: a daemon that is behind the server's release, a terminal holder that is not running, and a host's own problem; errors before warnings; and print what it read as JSON with `--json`</must>
<then>one command says what is wrong with a whole installation</then>
</rule>

<rule id="health_bundle" refs="system.command_line">
<must>write with `rookery health --bundle FILE` a file that only its owner can read, holding what the command read: the server's status and problems, the hosts and their facets, the plugins, the failed jobs and the end of each one's log, with every secret value replaced</must>
<then>an admin hands the bundle to whoever helps without handing over a secret</then>
</rule>
