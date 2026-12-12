# Hosts and their daemon {#hosts}

<term id="host_type" aliases={["host type"]}>
What a host is for: `managed`, a server Rookery applies; `nest`, a host where machines are
made; or `workstation`, a machine people and agents work on, with a desktop.
</term>

<term id="agent_account" aliases={["agent account"]}>
The host's account that agents and members work as: `agent` unless the host was joined with
another, or a workstation's apply names one.
</term>

<term id="host_resource" aliases={["host resource"]}>
The [resource](#storage.access.resource) a host's grants, jobs and space links name it by: `host://` and its [id](#topology.host_id).
</term>

<rule id="typed_operations" refs="system.host_daemon">
<must>offer a host's built-in operations as typed methods of `rookery.host@1`: status, power, package upgrades, sessions, files, units, logs, processes, network and apply</must>
</rule>

<rule id="host_stats" refs="system.host_daemon">
<must>answer the load averages, CPU use, memory, swap, mounted filesystems, network interfaces, GPUs and systemd unit counts it reads now, with when it read them and how long since boot, when `rookery.host` is asked for `stats`, which needs `use`</must>
</rule>

<rule id="host_storage_status" refs="system.host_daemon">
<must>add to the answer of `rookery.host` `status` the free and total bytes of the root filesystem and, where the host sets a disk quota on the [agent account](#hosts.hosts.agent_account), its used bytes and its limit, and leave the field out when it cannot read them</must>
</rule>

<rule id="low_storage_event" refs="system.host_daemon">
<when>it starts, and every 5 minutes after</when>
<while>the root filesystem has less than 10% or 5 GiB free</while>
<must>tell `rookery.host` `watch_events` a `low_storage` event with the path, the free bytes and the total bytes once, and tell it again only after the filesystem has had more than 15% free</must>
</rule>

<rule id="quota_low_event" refs="system.host_daemon">
<when>it reads the agent account's disk quota, which it does at the same times, and only where the host has the `quota` command</when>
<while>the account uses 90% or more of its block soft limit, or of its hard limit when there is no soft one</while>
<must>tell `rookery.host` `watch_events` a `quota_low` event with the filesystem, the bytes left and the limit once, and tell it again only after the account has used less than 85%</must>
</rule>

<rule id="host_watch_events" refs="system.host_daemon">
<must>answer, when `rookery.host` is asked for `watch_events`, which needs `use`, first the events whose condition is active, then each event as it begins, until the call ends</must>
</rule>

<rule id="storage_action" refs="system.host_daemon">
<must>offer on every host type the feature `host/storage` with an action `storage` that requires `manage`, and answers one line, `LABEL`, `BYTES` and `PATH` separated by tabs, for the agent account's home, `/srv/agent` where it exists, the journal, the package cache, `/tmp`, `/var/tmp` and the ten largest `target` and `node_modules` folders under those homes, then the output of each executable in `/etc/rookery/storage.d`</must>
</rule>

<rule id="cleanup_action" refs="system.host_daemon">
<must>offer in `host/storage` an action `cleanup` that requires `manage` and runs as root, so that it works when the agent account is over its quota, and that empties the package cache, trims the journal to 7 days, removes files in `/tmp` and `/var/tmp` older than 3 days that no process holds, and runs each executable in `/etc/rookery/cleanup.d`; it deletes no project, volume or `target` folder, except the `target` folders that hold a `CACHEDIR.TAG` when its input `targets` is true</must>
</rule>

<rule id="storage_drop_ins" refs="system.host_daemon">
<must>leave what a feature's caches take to the feature: the feature installs an executable in `/etc/rookery/storage.d` that prints its lines, and one in `/etc/rookery/cleanup.d` that clears them as the agent account, and only for the tools the host's apply installed; the toolchains, Docker and Unity do this, and Unity's `Library` folders are only reported</must>
</rule>

<rule id="host_exec" refs="system.host_daemon">
<must>run a program to its end as the [agent account](#hosts.hosts.agent_account) with the arguments, folder, environment and standard input a call gives, and answer its exit status, standard output and error cut to what one message holds, whether that cut them and whether its timeout ended it, when `rookery.host` is asked for `exec`, which needs `use`; it refuses an empty command, and a timeout it is given over an hour is cut to an hour</must>
</rule>

<rule id="host_exec_privileged" refs="system.host_daemon">
<must>run a program to its end as the account a call names, such as root, as `exec` does, when `rookery.host` is asked for `exec_privileged`, which needs `manage`, and refuse an account the host has not got</must>
</rule>

<rule id="host_open_privileged" refs="system.host_daemon">
<must>open a terminal or a process as the account a call names, such as root, when `rookery.host` is asked for `open_privileged`, which needs `manage`, and refuse an account the host has not got</must>
</rule>

<rule id="host_list_all" refs="system.host_daemon">
<must>list every session on the host, of every account and owner, when `rookery.host` is asked for `list_all`, which needs `manage`</must>
</rule>

<rule id="host_watch_only" refs="system.host_daemon">
<must>answer the sessions a call names that exist and the caller may use, then each change of those alone, until the call ends, when `rookery.host` is asked for `watch_only`, which needs `use`, and refuse a call that names none</must>
</rule>

<rule id="host_update_rookeryd" refs="system.host_daemon">
<must>fetch the server's build for the host's system from `rookery.release`, check its SHA-256, put it in place of the program in one rename and have systemd restart the daemon after the call is answered, when `rookery.host` is asked for `update_rookeryd`, which needs `manage`, leaving the host unchanged when it already runs that build unless the call forces it; it refuses a daemon in single mode, an update already under way and a system the server holds no build for</must>
</rule>

<rule id="host_listeners" refs="system.host_daemon">
<must>answer the sockets listening on the host, each with its address, port, protocol and the program that holds it when known, when `rookery.host` is asked for `listeners`, which needs `use`</must>
</rule>

<rule id="host_files_as" refs="system.host_daemon">
<must>act as the account a call names, `root`, `agent`, `operator` or a person's account, within that account's roots, in the `rookery.host` file methods `stat_as`, `list_as`, `read_as`, `write_as`, `remove_as` and `rename_as`, which need `manage`, writing what it makes as that account and refusing an account the host has not got</must>
</rule>

<rule id="host_files_facet" refs="system.host_daemon">
<must>publish on its node, beside `rookery.host`, the facet `host.<id>.files` that implements `sparrow.files` over the folders the `rookery.host` file methods reach, with the host's absolute paths as its paths, acting as the [agent account](#hosts.hosts.agent_account), and answer each call at `use`</must>
<then>an editor opens the host's files as a folder of the `sparrow:` file system with nothing of Rookery's, and sees what the `Files` methods show</then>
</rule>

<rule id="host_files_roots" refs="system.host_daemon">
<must>let the facet's calls reach a path only within the roots of the file methods, write only in the agent's home and in the roots that are writable, refuse the rest with `permission_denied`, follow a symbolic link only to a path in a root, and take a path above the roots as a folder that holds only the folders on the way to them, which no call changes</must>
<then>what the kernel refuses the agent account is refused with `permission_denied` too, and no call leaves the roots</then>
</rule>

<rule id="host_files_writes" refs="system.host_daemon">
<must>write a file through a temporary file in its folder, renamed over it when the data ends, keeping the permissions of a file it replaces and making the file as the agent account, and make no folder that the call did not name</must>
<then>an interrupted write leaves the file as it was</then>
</rule>

<rule id="host_files_watch" refs="system.host_daemon">
<must>tell the changes of a path the facet's `watch` names from the kernel's notifications, as the agent account may see them, and end a watch with `resource_exhausted` where the system cannot keep one more</must>
</rule>

<rule id="host_files_named" refs="system.host_daemon">
<must>name the facet and the agent account's home in the host's records, as `files_facet` and `home` of `rookery.hosts` `HostInfo` and of `rookery.host` `status`</must>
<then>a view of a host opens its files at the folder of the account without composing a name</then>
</rule>

<rule id="power_refused" refs="system.host_daemon">
<while>sessions run on the host</while>
<must>refuse to reboot, power off or suspend it unless the call forces it</must>
</rule>

<rule id="files_as_agent" refs="system.host_daemon">
<must>act on files as the [agent account](#hosts.hosts.agent_account), with its home as the root, and act as root or another account of the host only in the methods that require `manage`</must>
</rule>

<rule id="host_files" refs="system.host_daemon">
<must>keep on the host only its identity, name, hub URL and pin, its key, its link credential and its own record of the last apply, and take nothing else as configuration</must>
</rule>

<rule id="record_rebuilds" refs="system.host_daemon">
<when>it starts</when>
<must>publish the facets of its last successful apply again from its own record, without the server</must>
</rule>

<rule id="daemon_unit_ordering" refs="system.host_daemon">
<must>order rookeryd's unit after `network.target` only, with no `Wants=` or `After=` on `network-online.target`</must>
<rationale>rookeryd dials the hub again on its own whenever the link is down, so it needs no network up before it starts, and a machine that waits for its network manager's online check, as a workstation's container does until its timeout, would leave rookeryd waiting to start and the host offline for minutes after every restart</rationale>
</rule>

<rule id="host_names" refs="system.server">
<must>let a host's name change while its [id](#topology.host_id) never does, and show a machine under its host's current name</must>
</rule>

<rule id="remove_host" refs="system.server">
<must>remove a host as a job, destroying its machine too only when asked, and leaving the machine without a host otherwise</must>
</rule>

<rule id="hosts_in_spaces" refs="system.server">
<must>answer, when `rookery.hosts` is asked for `list` with a `space`, only the hosts whose [resource](#hosts.hosts.host_resource) is [linked](#projects.spaces.link) to that space, and refuse with `not_found` a space the caller may not view; show on every host's record the spaces it is linked to that the caller may view; and drop a host's links when it is removed</must>
</rule>

<rule id="older_hosts_link" refs="system.server">
<must>keep publishing the earlier, compatible documents of the interfaces hosts implement, so a host whose daemon predates an additive change still links, and fail only the methods it lacks</must>
</rule>

<rule id="quarantined_facets_daemon" refs="system.host_daemon">
<when>the hub quarantines one or more of the host's facets</when>
<must>keep the host's link active, continue serving its remaining facets and log and report the quarantined facets with their reasons</must>
</rule>

<rule id="quarantined_facets" refs="system.server">
<when>the hub's watch reports quarantined facets for a host</when>
<must>keep the host's state online and carry each quarantined facet with its reason in `rookery.hosts` (`Hosts.list`, `Hosts.get`, `Hosts.getByName`, `Hosts.watch`)</must>
</rule>

<term id="capability">
Something a client offers on a host: `terminals`, `files` or `units`, each served by a service
of the host's own facet, `Sessions`, `Files` and `Units`.
</term>

<rule id="capabilities_live" refs="system.server">
<must>report a host's capability as ready only while the hub's live schema has the host's facet, admitted rather than quarantined, with the capability's service</must>
<then>a record in Rookery's state alone never makes a capability ready</then>
</rule>

<rule id="connection_views" refs="system.server">
<must>mark a terminal or desktop ready on `HostInfo` only for an online host the caller can use, when its admitted facet offers that page and the services it needs. Report a change to either in `Hosts.watch`. If an online host has no admitted facet, report the common workspace problem on `HostInfo` as well as on each affected capability</must>
</rule>

<rule id="capabilities_listed" refs="system.server">
<must>carry every capability of a host with whether it is ready in `rookery.hosts` (`Hosts.list`, `Hosts.get`, `Hosts.getByName`, `Hosts.watch`)</must>
</rule>

<rule id="capability_reasons" refs="system.server">
<must>give a capability that is not ready a reason and what to do next: `host.not_joined`, `host.offline`, `host.quarantined` or `host.capability_missing`</must>
</rule>

<rule id="unjoined_machine_host" refs="system.server">
<must>give a host that never joined and whose machine failed the problem `host.machine_failed`, which says to retry or remove the machine</must>
</rule>

<rule id="capabilities_follow_schema" refs="system.server">
<must>tell `Hosts.watch` callers a host again when the hub's schema adds or drops its facet</must>
</rule>

<rule id="units_failure_reason" refs="system.host_daemon">
<must>fail `Units.list` with a failed precondition whose reason is `host.no_systemd` on a host without systemd, and `host.units_unavailable` with what systemd said when it cannot list them</must>
</rule>

<rule id="hosts_ssh_key" refs="system.server">
<must>make the server's SSH key the first time it is asked for and answer its public half as an `authorized_keys` line and its SHA-256 fingerprint when `rookery.hosts` is asked for `ssh_key`, which needs `manage`, refusing with a failed precondition when the server has no state directory to keep it in</must>
</rule>

<rule id="hosts_rollout" refs="system.server">
<must>apply the hosts a call names, or every host that can be applied, as one job, only those of the types it names, at most four at a time and stopping at the first failure when asked, each host as a job of its own, when `rookery.hosts` is asked for `rollout`, which needs `manage`, and refuse more than four at a time or an id no host has</must>
</rule>

<rule id="hosts_update_rookeryd" refs="system.server">
<must>update the named hosts, or every online host the caller manages that is behind, to the server's build as one job, four at a time, waiting until each host answers on the new build, when `rookery.hosts` is asked for `update_rookeryd`, which needs `manage` on each host and replaces a host that already runs the build only when the call forces it; it refuses when the server offers no build and when no host it would update is behind</must>
</rule>

<rule id="rookery_host_apply_methods" refs="system.host_daemon">
<must>offer each `Apply` method of `rookery.host` as its declaration gives it: `apply` at `manage` unpacks a bundle, runs it with ansible-playbook on the host and streams its output</must>
</rule>

<rule id="rookery_host_docker_methods" refs="system.host_daemon">
<must>offer each `Docker` method of `rookery.host` as its declaration gives it: `act` at `manage` starts, stops, restarts or takes down a project, streaming the output; `create_volume` at `manage` makes a local volume labelled as Rookery's, and gives it its owner; `deploy` at `manage` writes a project's folder (mode 0700, files 0600 unless they say) and runs docker compose up -d --remove-orphans, streaming its output; `logs` at `use` answers a project's container logs, oldest first, then new lines with follow; `projects` at `use` answers every project on the host; `remove_volume` at `manage` removes a volume; `status` at `use` answers a project's containers, with their state and health; `volume` at `use` answers one volume, measured; `volumes` at `use` answers the volumes on the engine</must>
</rule>

<rule id="rookery_host_files_methods" refs="system.host_daemon">
<must>offer each `Files` method of `rookery.host` as its declaration gives it: `accounts` at `manage` answers the accounts the file methods may act as, with their roots: root, the agent, the operator and the people's accounts; `list` at `use` answers a page of what a folder holds; `read` at `use` answers a file's content as a byte stream; `remove` at `use` removes a file, or a folder with recursive; `rename` at `use` renames a file or folder, a link itself, atomically within one root; `stat` at `use` answers what a path is, or nothing when nothing is there; `write` at `use` writes a file from a byte stream</must>
</rule>

<rule id="rookery_host_host_methods" refs="system.host_daemon">
<must>offer each `Host` method of `rookery.host` as its declaration gives it: `power` at `manage` reboots the host, powers it off or suspends it; `set_hub` at `manage` writes the hub address and its fallbacks to the host's identity file and answers, leaving the current connection up; `status` at `use` answers who the host is, what runs on it and what was applied, without measuring anything; `update` at `manage` upgrades the system's packages with apt, as root, in a session the caller owns</must>
</rule>

<rule id="rookery_host_logs_methods" refs="system.host_daemon">
<must>offer each `Logs` method of `rookery.host` as its declaration gives it: `follow` at `manage` answers journal entries, then each one as it is logged, until the caller ends the call; `read` at `manage` answers journal entries, oldest first</must>
</rule>

<rule id="rookery_host_network_methods" refs="system.host_daemon">
<must>offer each `Network` method of `rookery.host` as its declaration gives it: `connect` at `use` answers a TCP connection to a port on the host's loopback that a feature of the last good apply declares (Network.ports); `dial` at `manage` answers a TCP connection to an address on the host's own networks, for Rookery to reach the endpoints of resources; `ports` at `use` answers the ports Network.connect reaches: those the applied features declare</must>
</rule>

<rule id="rookery_host_processes_methods" refs="system.host_daemon">
<must>offer each `Processes` method of `rookery.host` as its declaration gives it: `list` at `use` answers the processes, from /proc; `signal` at `manage` sends a signal to a process</must>
</rule>

<rule id="rookery_host_sessions_methods" refs="system.host_daemon">
<must>offer each `Sessions` method of `rookery.host` as its declaration gives it: `adopt` at `manage` makes the caller a participant of a session of another account, such as root's or an action's; `attach` at `use` joins a session: its output as a byte stream, live, and the caller's input as another; `close` at `use` ends a session (HUP, then TERM and KILL for a terminal, KILL after 5 seconds for a process) and forgets it with its output; `get` at `use` answers one session; `list` at `use` answers the sessions the caller may use, running and ended: every session of the agent account, and those of other accounts the caller opened or adopted; `open` at `use` opens a terminal or a process as the agent account; `output` at `use` answers a part of what a session wrote, by bytes or by its last lines; `resize` at `use` gives a terminal a new size; `screen` at `use` answers a terminal's screen as text; `signal` at `use` sends a signal to a session's process group; `watch` at `use` answers the sessions the caller may use, then each change as it happens, until the caller ends the call; `write` at `use` types into a terminal or writes to a process's input, without attaching</must>
</rule>

<rule id="rookery_host_terminals_methods" refs="system.host_daemon">
<must>offer each `Terminals` method of `rookery.host` as its declaration gives it: `interrupt` at `use` presses the stop key in a terminal and tells what happened; `keep` at `use` sets whether a terminal replaces a lost program with a shell; `keys` at `use` presses named keys in a terminal, encoded for the program's keyboard modes; `kill` at `use` ends a terminal's program (HUP, TERM, then KILL) and keeps the terminal, finished, with its screen and history; `label` at `use` sets or removes a terminal's labels; `put` at `use` puts a file beside a terminal, on its host, for its program to read; `run` at `use` starts a program or a template with its task in a terminal as the agent account; `send` at `use` pastes text into a terminal and presses Enter, once a person typing there has paused, and can wait for the turn it starts; `status` at `use` answers the terminal holder of the agent's terminals, started when it does not run; `templates` at `use` answers the templates terminals can be started as; `wait` at `use` waits until a terminal's program goes quiet, prints a text, or ends</must>
</rule>

<rule id="rookery_host_units_methods" refs="system.host_daemon">
<must>offer each `Units` method of `rookery.host` as its declaration gives it: `act` at `manage` starts, stops, restarts, reloads, enables or disables a unit; `get` at `use` answers one unit with its properties; `list` at `use` answers the units and their state</must>
</rule>

<rule id="rookery_hosts_actions_methods" refs="system.server">
<must>offer each `Actions` method of `rookery.hosts` as its declaration gives it: `apply` at `use` builds the host's bundle and applies it on the host, as a job</must>
</rule>

<rule id="rookery_hosts_hosts_methods" refs="system.server">
<must>offer each `Hosts` method of `rookery.hosts` as its declaration gives it: `add` at `manage` adds a host, pending, and enrols it over SSH from the server, as a job; `invite` at `manage` adds a host, pending, with a one-time [host invite](#hosts.enrolment.host_invite) it joins with; `probe` at `manage` reads a host's SSH host key without logging in, for the caller to confirm before add; `remove` at `use` removes a host with its grants, its hub link and its link credential, as a job; `runAction` at `use` starts an applied feature's action that declares a job, as a job; `update` at `use` renames a host or changes its labels</must>
</rule>

<rule id="hosts_run_action" refs="system.server">
<must>start the action a call names as a job of kind `hosts.action` on the subject `host://<id>`, with its arguments as `key=value` inputs of the action method's input, when `rookery.hosts` is asked for `runAction` at `use`, and answer the job's id; it refuses with `not_found` an id no host has, with `permission_denied` a caller without the level the action's `sparrow.level` annotation gives on that host (`use` for `use`, `manage` for `manage`), and with `invalid_argument` a plugin, feature or action the host has not applied, an action that does not declare `rookery.job`, and arguments that do not convert to the action method's input</must>
</rule>
