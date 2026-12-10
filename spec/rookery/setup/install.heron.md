# Installing {#install}

<rule id="remote_is_local" refs="system.command_line">
<must>install over SSH by copying itself to the server and running the local install there</must>
<then>the two can't drift</then>
</rule>

<rule id="preflight" refs="system.command_line">
<must>check every precondition first and report every problem at once with its fix, show the plan, and ask only what has no default</must>
</rule>

<rule id="resumable_steps" refs="system.command_line">
<must>run the install as steps that each check before acting, so a second run resumes or changes nothing, and upgrades the program and its units</must>
</rule>

<rule id="firewall_revert" refs="system.command_line">
<must>install a host firewall that allows only SSH and the edge's ports, or only SSH when a relay carries the edge, and revert it after 3 minutes unless it is confirmed from a new SSH connection</must>
</rule>

<rule id="secrets_in_files" refs="system.command_line">
<must>write generated secrets to private files on the server, never to a command line, a log or the configuration</must>
</rule>

<rule id="server_status" refs="system.command_line">
<must>report what is unhealthy on the server and, for each problem, the command that fixes it</must>
</rule>

<rule id="checked_download" refs="system.command_line">
<must>check a downloaded program against the release's SHA-256 sums before running it</must>
</rule>

<rule id="server_uninstall" refs="system.command_line">
<must>remove a server installed with systemd with `rookery server uninstall`, as root on it, stopping and removing its units, its hub program and its names in `/etc/hosts`, and keeping its configuration, its state, its database and the firewall, and remove those and the system account too only with `--purge`, after a confirmation that names them, which `--yes` gives</must>
<then>the command first prints the backup command, the program stays while the machine's own host runs it, an install after an uninstall without `--purge` finds the server as it was, and a purge drops the database and role that the install made in Ubuntu's Postgres, never the package nor the database that `--database` named</then>
</rule>

<rule id="server_uninstall_remote" refs="system.command_line">
<must>remove a server installed with systemd over SSH with `rookery server uninstall [USER@]HOST`, as root on it, by copying itself to the server and running the uninstall there, and confirm a `--purge` on this machine before anything on the server changes</must>
<then>the install's copies on the server go too, and a purge also removes what this machine keeps of the server</then>
</rule>
