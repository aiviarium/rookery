# The console {#console}

Rookery publishes no web module. Any client may draw a console for every `rookery.console`
facet it finds.

<rule id="admin_parity" refs="system.server">
<must>offer through its facets everything the console administers: people, groups, grants, plugins and sources with their keys, profiles, hosts and their invites, machines, provisioners, jobs and audit</must>
</rule>

<rule id="cli_only" refs="system.command_line">
<must>keep to the command line what needs root on the machine it runs on or a key that stays with a person: the server's status and doctor, installs, relays, joining a host, the host daemon, signing plugins, and signing in and out</must>
</rule>

<rule id="forms_from_types" refs="system.server">
<must>annotate every struct a client fills in with labels, help, defaults, secrets, choices and groups, so a client draws its form from the schema alone</must>
</rule>

<rule id="console_host_page" refs="system.server">
<must>answer in one call what a host's page shows, its name, state and when it last spoke, the jobs running on it that the caller may see and the caller's level on it, when `rookery.console` is asked for `host_page`, which needs `use`, and answer not found for a host that is not there</must>
</rule>

<rule id="console_overview" refs="system.server">
<must>answer in one call what the start page shows, at most 50 hosts with problems first and a count of hosts by state, the jobs running that the caller may see, the jobs that failed in the last day and the caller's unread notifications, when `rookery.console` is asked for `overview`, which needs `use`</must>
</rule>

<rule id="web_set_source" refs="system.server">
<must>replace the web source with the address, checksum or checksum address a call gives, fetching nothing and dropping what the previous source left as candidate, when `rookery.web` is asked for `set_source`, which needs `manage`; the address is `https`, or `http` with a checksum or on loopback, and a server that keeps no web builds refuses</must>
</rule>

<rule id="web_remove_source" refs="system.server">
<must>remove the web source and its candidate, keeping the versions already unpacked, when `rookery.web` is asked for `remove_source`, which needs `manage`</must>
</rule>
