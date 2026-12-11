# Views {#views}

People reach Rookery through views, Sparrow's `sparrow.views` values, that a stock renderer draws: the hub derives a
view of every facet from its schema and descriptions, and a few facets author theirs in their
interface's tree. Rookery publishes no web module, web build or client code.

<rule id="admin_parity" refs="system.server">
<must>offer through its facets everything an administrator does: people, groups, grants, plugins and sources with their keys, profiles, hosts and their invites, machines, provisioners, jobs and audit</must>
</rule>

<rule id="cli_only" refs="system.command_line">
<must>keep to the command line what needs root on the machine it runs on or a key that stays with a person: the server's status and doctor, installs, relays, joining a host, the host daemon, signing plugins, and signing in and out</must>
</rule>

<rule id="forms_from_types" refs="system.server">
<must>describe every facet, service, method, type and field a person reads or fills in with Sparrow's description annotations, `sparrow.title`, `sparrow.doc`, `sparrow.icon`, `sparrow.examples` and `sparrow.constraints` with the `password` format for a secret, and with `sparrow.role`, `sparrow.unit`, `sparrow.media_type` and `sparrow.effect` wherever a field's or a method's name doesn't already give the role or the effect it has, written from the doc comments and annotations of the interface's tree, a facet's own from those of the facet block its tree writes of the interface's name</must>
<then>a renderer draws every form and label, and every thing's entry and heading, from the schema alone</then>
</rule>

<rule id="states_toned" refs="system.server">
<must>give each value of an enum that says how a thing stands, the states of hosts, machines, jobs and their steps, services, containers and their health, accounts and upgrades, and the levels of log lines, a `sparrow.tone`: `positive` where it's well, `caution` where it needs a look, `critical` where it failed or is lost, `info` where it's on its way, and `neutral` otherwise</must>
<then>every renderer draws a state as a badge a person reads at a glance, in its own colours</then>
</rule>

<rule id="derived_by_default" refs="system.server">
<must>author views only for `rookery.hosts`, `rookery.machines` and `rookery.jobs`, and leave every other facet to the main view the hub derives</must>
<rationale>these three are where people act most, and a view written for them puts the command a person wants first on each entry, as `apply` on a host, and follows a job's log as it's written; every other facet's things, and the calls on them, are drawn well enough by the derived view</rationale>
</rule>

<rule id="no_client_code" refs="system.server">
<must_not>serve code, files or modules for a client to load, for itself or for a plugin</must_not>
</rule>

<rule id="hosts_views" refs="system.server">
<must>author in `rookery.hosts` a main view whose commands are forms of `add` and `invite`, and whose body is a collection of `watch`, drawn as a table of each host's name, state, type, version and last contact, keyed by its id, dropping a removed host, opening the view `host` and offering `apply` as each entry's primary command; and a view `host`, whose input is a `HostId`, that is a record of `get` in groups, with the commands `apply` as the primary one, a check by `apply`, a form of `run_action`, a form of `update` that starts from the host as `get` gives it, and `remove`, destructive, confirmed and back to the main view, each with the host set from the input</must>
</rule>

<rule id="machines_views" refs="system.server">
<must>author in `rookery.machines` a main view that is a collection of `list`, drawn as a table of each machine's name, state, provisioner and address, opening the view `machine`, with `destroy`, destructive and confirmed, on each entry; and a view `machine`, whose input is a `MachineId`, that is a record of `get` and a collection of `logs` laid out as a log, with the commands `refresh`, `retry`, forms of `set_power` and `exec`, and `destroy`, destructive, confirmed and back to the main view, each with the machine set from the input</must>
</rule>

<rule id="jobs_views" refs="system.server">
<must>author in `rookery.jobs` a main view that is a collection of `list`, drawn as a table of each job's kind, subject, state, creation and start, titled by its kind, opening the view `job`; and a view `job`, whose input is a `JobId`, that is a record of `get`, a collection of its steps, and a collection of the log lines `watch` streams, laid out as a log, with the commands `retry` and `cancel`, destructive and confirmed, each with the job set from the input</must>
</rule>

<rule id="views_tested_as_values" refs="system.server">
<must>check each authored view as a value, by the views its tree compiles to and the calls each of its elements leads to, with no browser</must>
</rule>
