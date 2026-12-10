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
<must>describe every facet, service, method, type and field a person reads or fills in with Sparrow's description annotations, `sparrow.title`, `sparrow.doc`, `sparrow.icon`, `sparrow.examples` and `sparrow.constraints` with the `password` format for a secret, written from the doc comments and annotations of the interface's tree, a facet's own from those of the facet block its tree writes of the interface's name</must>
<then>a renderer draws every form and label from the schema alone</then>
</rule>

<rule id="derived_by_default" refs="system.server">
<must>author views only for `rookery.hosts`, `rookery.machines` and `rookery.jobs`, and leave every other facet to the main view the hub derives</must>
<rationale>a derived view can't bind a listed item to the calls that act on it, and these three lists are where people act on items: every long call ends in a job</rationale>
</rule>

<rule id="no_client_code" refs="system.server">
<must_not>serve code, files or modules for a client to load, for itself or for a plugin</must_not>
</rule>

<rule id="hosts_views" refs="system.server">
<must>author in `rookery.hosts` a main view that shows `watch` as a live list of each host's name, state and last contact, one row for each host by its id, which a change replaces and a removal drops, with a link to the view `host` and an `apply` action for the item's host, and a view `host`, whose input is a `HostId`, that shows `get` and offers `apply`, `remove` with a confirmation, and forms of `update` and `run_action`, each with the host set from the input</must>
</rule>

<rule id="machines_views" refs="system.server">
<must>author in `rookery.machines` a main view that shows `list` with each machine's name, state and provisioner, a link to the view `machine` and a `destroy` action with a confirmation for the item's machine, and a view `machine`, whose input is a `MachineId`, that shows `get` and `logs`, and offers `retry`, `refresh` and forms of `set_power` and `exec`, each with the machine set from the input</must>
</rule>

<rule id="jobs_views" refs="system.server">
<must>author in `rookery.jobs` a main view that shows `list` with each job's kind, subject, state and start, and a link to the view `job` for the item's job, and a view `job`, whose input is a `JobId`, that shows `watch` as a live stream of the job's steps and log, and offers `cancel` and `retry`, each with the job set from the input</must>
</rule>

<rule id="views_tested_as_values" refs="system.server">
<must>check each authored view as a value, by the views its tree compiles to and the calls each of its elements leads to, with no browser</must>
</rule>
