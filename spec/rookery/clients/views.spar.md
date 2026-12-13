# Views {#views}

People reach Rookery through views, Sparrow's `sparrow.views` values, that a stock renderer draws: the hub derives a
view of every facet from its schema and descriptions, and facets author their own as Sparrow markup in their
interface trees. Each named view uses the same service methods and types as the command line.
The projection supplies the standard view value to every renderer. Rookery publishes no web module, web build or client code of its own, besides the code assets
that its host facets bring so that a stock client can reach a host: [a desktop, a terminal and a module for VS
Code](#hosts.host_clients).

<rule id="admin_parity" refs="system.server">
<must>offer through its facets everything an administrator does: people, groups, grants, plugins and sources with their keys, profiles, hosts and their invites, machines, provisioners, jobs and audit</must>
</rule>

<rule id="cli_only" refs="system.command_line">
<must>keep to the command line what is bootstrap by nature, runs on a machine before that machine has a server to ask or needs root there, or needs a key that stays with a person: signing in and out, installing and uninstalling the server, joining, rehoming and starting a host, the server's own local checks of its units and files, the firewall's confirmation, which a person gives from a new connection to the machine, a relay's pairing token, which its machine's key store signs, updating the program, signing plugins and the host daemon</must>
</rule>

<rule id="facet_methods_for_the_rest" refs="system.command_line">
<must>offer as facet methods the rest of what the command line does, so a person who is signed in from any client can do it: the server's health, which is what `rookery health` reads, a first-boot document for a machine, and what the other commands ask the server for</must>
</rule>

<rule id="forms_from_types" refs="system.server">
<must>describe every facet, service, method, type and field a person reads or fills in with Sparrow's description annotations, `sparrow.title`, `sparrow.doc`, `sparrow.icon`, `sparrow.examples` and `sparrow.constraints` with the `password` format for a secret, and with `sparrow.role`, `sparrow.unit`, `sparrow.media_type` and `sparrow.effect` wherever a field's or a method's name doesn't already give the role or the effect it has, written from the doc comments and annotations of the interface's tree, a facet's own from those of the facet block its tree writes of the interface's name</must>
<then>a renderer draws every form and label, and every thing's entry and heading, from the schema alone</then>
</rule>

<rule id="effects_declared" refs="system.server">
<must>give each method that destroys, replaces or ends something, such as a host's power, closing a session, killing a terminal, restoring a backup, moving the server, upgrading it, uninstalling a plugin, accepting a source, pruning volumes and stopping a deploy, the effect `delete`, so a renderer asks for confirmation and marks the command destructive</must>
</rule>

<rule id="reads_declared" refs="system.server">
<must>give each method that only reads, and whose name is a noun instead of get, list or watch, the effect `read`, with the `idempotent` flag, so a renderer shows it as a read</must>
</rule>

<rule id="tones_destructive" refs="system.server">
<must>give a value of an enum that destroys, such as Compose's `down`, the tone `critical`</must>
</rule>

<rule id="things_keyed" refs="system.server">
<must>keep the key of a thing the wire type its published interface gave it, mark the field that names the thing with the role `id`, and give that field the `@ref` of the view that shows one thing; where a view's input must be a type the facet declares, give the facet an alias of the key and a call that takes it, beside the calls that take the plain key, as `service` of `rookery.services`, `get` of `rookery.provisioners` and `of_provisioner` of `rookery.machines` do</must>
<then>the hub derives the thing's record, the collection of its lister, an entry's open and the actions on each row from the schema alone</then>
<rationale>a hub that knew an interface checks the next one against it, and quarantines a facet whose field or method changed its type under the same version, so a key may gain an alias only where nothing published takes it; a key made of several parts, such as a secret's namespace, name and scope, is not a thing's id until Sparrow can name one</rationale>
</rule>

<rule id="text_for_people" refs="system.server">
<must>carry text a person reads or writes as a String, or as Bytes with a `text/*` media type where the bytes are what a program needs, and give what a program ran or a terminal printed as bytes beside its text, UTF-8 with invalid sequences replaced, so the bytes stay exact for a program and a person reads the text</must>
</rule>

<rule id="text_from_text" refs="system.server">
<must>offer the creation and editing of a document, and the contents of a deployed file, from text, beside the calls that take bytes</must>
</rule>

<rule id="secrets_typed_as_secrets" refs="system.server">
<must>give a secret a person enters the `password` format, on the String or Bytes that carries it, and the facet's methods that take a secret never return it</must>
</rule>

<rule id="one_way_each" refs="system.server">
<must>offer each thing one way to be done in a facet: one call restores a backup, naming it or taking the one the server holds</must>
</rule>

<rule id="instances_titled" refs="system.server">
<must>title the facets a host publishes whose definition is the host's own, its host facet, its packages and its provisioners, with its host's name, so the facets of different hosts are told apart in any client's list</must>
</rule>

<rule id="facets_titled" refs="system.server">
<must>give every facet it publishes a title and a description that a client lists it by: those of its interface's tree, a feature's facet the label and description of the feature, and `rookery.directory`, whose interface is Sparrow's, a title and description of Rookery's own</must>
<then>no facet of Rookery's or of a host's shows in a client as its bare name</then>
</rule>

<rule id="numbers_carry_units" refs="system.server">
<must>give each number of an interface's types that measures something, in a field of a struct, its unit, as `@unit`: `By` for bytes, including the offsets and lengths within a file, a blob or an output, `ms` for durations and timeouts, `1` for a ratio of 1 such as a CPU's use, `%` for a share of 100, and a count of something in braces, as `{session}` or `{message}`</must>
<then>a client draws a size as kB, MB or GB, a duration as seconds, minutes or hours, and a ratio as a percentage, where it drew the raw number</then>
<rationale>a unit changes no wire type, so adding it leaves the interface's hash and every client alone</rationale>
</rule>

<rule id="non_measures_unitless" refs="system.server">
<must>leave a number that is no measure without one: a revision, a seq or a version, an id, a pid, a port, a permission mode, an exit status, a page's limit, a match's score and the bounds of a setting, which are in the setting's own unit; the core library's error details are Sparrow's and carry none</must>
</rule>

<rule id="feature_facets_shared" refs="system.server">
<must>keep the definition of a feature's facet the same on every host that applied the feature, so it carries no host's name, and tell those facets apart by their names</must>
</rule>

<rule id="states_toned" refs="system.server">
<must>give each value of an enum that says how a thing stands, the states of hosts, machines, jobs and their steps, services, containers and their health, accounts and upgrades, and the levels of log lines, a `sparrow.tone`: `positive` where it's well, `caution` where it needs a look, `critical` where it failed or is lost, `info` where it's on its way, and `neutral` otherwise</must>
<then>every renderer draws a state as a badge a person reads at a glance, in its own colours</then>
</rule>

<rule id="derived_by_default" refs="system.server">
<must>author the main view, and the view of a thing where it has more to offer than a record, for the facets a person operates Rookery with: `rookery.hosts`, `rookery.host`, `rookery.machines`, `rookery.provisioners`, `rookery.profiles`, `rookery.plugins`, `rookery.services`, `rookery.jobs`, `rookery.server`, `rookery.release`, `rookery.local` and `rookery.catalogue`, and leave to the view the hub derives the facets whose things and calls it draws well enough: apps, storage, and the facets a host publishes for its features, its packages and its provisioner</must>
<rationale>an authored view puts the command a person wants first on each entry, follows a job's log as it's written, and leads from one facet to the next; the facets a host publishes carry no authored view because the host's own program writes their definitions</rationale>
</rule>

<rule id="every_method_reachable" refs="system.server">
<must>reach every method a client draws from the navigation or main view of its facet, by a form, a command, a collection's entry or a link, or by the main view's `rest`, which draws the methods it names nowhere, and name each method of a thing in the view of that thing, since the main view leaves them out</must>
<then>a person who can call a method finds it by clicking from the facet's main view; the methods no client draws, a stream that goes both ways, `Machines.connect` and the local-only recovery of the first administrator invite, which no form can carry, are listed by name in the check with the reason, and a person reaches them from the command line or a code asset</then>
</rule>

<rule id="ids_picked" refs="system.server">
<must>mark an alias or a field that names a thing of another facet with `@ref`, naming that facet and the view that shows one thing, so a form that asks for it offers the facets' things to choose from, and every id a command needs comes from a click on an entry, a link or a choice, not from typing</must>
<then>a host, a job, a machine, a plugin, a source, a service and a provisioner are chosen in any form that asks for one</then>
</rule>

<rule id="ids_unlisted" refs="system.server">
<must_not>mark with `@ref` the id of a blob, a message or a document, whose facets list nothing without input</must_not>
<rationale>a form offers choices from a call it can make with nothing entered</rationale>
</rule>

<rule id="principals_by_prefix" refs="system.server">
<must>mark the principal with one `@ref` for each kind that has a view, by the prefix its values start with: `user:` to the view of a person in `rookery.users` and `group:` to the view of a group in `rookery.groups`, each of which takes the principal as its whole key, and mark a field that names only people with the first alone</must>
<then>a form that asks for a principal, a member, a grant's holder or a person to notify, offers the people and the groups at once, and a principal shown anywhere leads to the person or the group; a node, a plugin, a guest and everyone, `*`, are shown as they are</then>
</rule>

<rule id="opens_without_entry" refs="system.server">
<must>write each view so that it opens with the calls it makes without anything a person has to enter: where a collection's call needs a part of its input, such as the words of a search, the collection asks for it as a `filters` entry and makes no call before it is set, and what a link or a reference opens exists</must>
<then>the test that opens every view through the bridge fails on a view that calls with a required part missing, on a reference that finds nothing, and on one that keys a view with a value of another kind</then>
</rule>

<rule id="downloads_drawn" refs="system.server">
<must>offer each call that answers a file, the program of a system, a server backup, a file of a host, a blob and a document, as a download in the view of the thing it is of: a button on the entry or the record, whose result a client saves as a file beside the details the call answers</must>
<then>no view says that a file can be had only from the command line</then>
</rule>

<rule id="several_chosen" refs="system.server">
<must>let a form that takes a list of things the facet keeps choose them, with `options` on the list's entry, as the hosts to apply or to update rookeryd on, and let an entry's command that takes a list send its own key, as marking one notification read</must>
<then>a person picks several hosts from the list of hosts, and none means all as the call says</then>
</rule>

<rule id="collection_directory" refs="system.server">
<must>group the Collections view of `rookery.data` by namespace. Show the namespace once as the group heading and open the rows of each collection from its name. Keep the fields available in the table</must>
</rule>

<rule id="lists_filtered_in_place" refs="system.server">
<must>narrow a list a view shows by the `filters` of its collection, as the audit record by actor, action, subject and time, the jobs by state, kind, subject, who made them and what started them, and the catalogue by group and source, and not by a form that makes the same call a second time</must>
<then>the list is filled once, the filters sit above it, and the person sees the entries change as they set one</then>
</rule>

<rule id="jobs_opened" refs="system.server">
<must>open the job in `rookery.jobs` after each command that starts one: applying a host, adding one, adding, installing or accepting a plugin source, starting or stopping a machine, deploying or rolling back a service, upgrading the server, restoring a backup and moving the server's address</must>
</rule>

<rule id="destructive_confirmed" refs="system.server">
<must>ask for confirmation, in the view, before each command whose method has the effect `delete`, and offer no such command as a button without it</must>
</rule>

<rule id="no_client_code" refs="system.server">
<must_not>serve code, files or modules for a client to load, for itself or for a plugin, other than the [code assets of `rookery.host` and `rookery.hosts`](#hosts.host_clients)</must_not>
</rule>

<rule id="document_content" refs="system.server">
<must>show metadata, preview, versions and a byte download on a document. Offer text content and editing only for a text media type of at most 1 MiB whose bytes are valid UTF-8. Offer editing only with use or manage on that document. For a full page download, including a version, name the current file by facet, path and revision where the caller can reach it. Resolve the file through the same folders and names as the files facet</must>
</rule>

<rule id="workspaces" refs="system.server">
<must>open the hub on Home with the person's spaces, recent activity and summaries of hosts, machines and jobs. Where the person cannot see the audit facet, say that activity is unavailable. Offer each space as a workspace with an overview, documents, channels, linked hosts and machines, members, jobs, activity, settings and links. Mark the spaces collection as a project destination. Open its full list with its creation action from navigation. Let clients switch projects in place and use the hosts and machines collections in their scoped pages as resource destinations, Channels as a channel destination and the space's queue as a job destination. Keep the pages and their separate tabs available. Mark the full host, machine and provisioner collections as resource destinations in navigation, available without choosing a project. Keep the commands of the full views, including adding a host and creating a machine. Let a person link a host or machine from its record by choosing the space. Name the space's folder on `rookery.documents.files` by its `files_path` and the host's folder on its own files facet by the agent's home</must>
<then>an editor opening a space as a window starts in that project's documents. A host window starts in the agent's home or at the root where the agent has no home</then>
</rule>

<rule id="navigation_groups" refs="system.server">
<must>declare the groups, order and icons of the places the caller may visit. Keep each place a separate section of its group. In Projects offer the spaces, Home and Documents, or the selected space's overview, documents, members, activity, settings and links. In Infrastructure offer Machines, Hosts, Provisioners, Profiles and Services, or only the space's Machines and Hosts. Keep Jobs in its own group and use the space's queue in a project. Keep People and access, Data and Operations available as hub groups</must>
<then>a reader can offer the named collections and their permitted commands within the sections, including on an empty list. A scoped section never draws from the full list if its collection is unavailable</then>
</rule>

<rule id="conversation_lists" refs="system.server">
<must>in Conversations declare distinct sections for Channels, Direct conversations and Group conversations. Ask only for the corresponding kind in each. In a project offer only Channels, restricted to that space. Give each entry the conversation's label and open it directly by its id under that label. Use Messages for the posts in a conversation</must>
</rule>

<rule id="people_and_groups" refs="system.server">
<must>show the selected person or group beside the list and offer each entry's own view by principal, so a form can pick one. Open access for a conversation by its URI</must>
</rule>

<rule id="channel_choices" refs="system.server">
<should>keep the choice to the channel name and outstanding counts. Show the topic with the selected channel. Offer New channel, Mark read, access and the menu as quiet commands with icons</should>
</rule>

<rule id="space_channels" refs="system.server">
<must>list only the active channels of the selected space, with unread messages and mentions. Use the same `ConversationId` for the selection, its address and the conversation beside the list. Give a direct link both the space and the channel id. Check that the selected channel belongs to that space before opening it, including on a restored link. Read the conversation before its messages. Mark it read only on the person's command, through the last sequence the conversation showed</must>
<then>listing, opening, following a link, restoring a selection and refreshing a badge never move the read position. Offer creation in a space only where the person can create a channel there, even when the list is empty</then>
</rule>

<rule id="conversation_commands" refs="system.server">
<must>offer the conversation's commands for its kind and the caller's level. Offer posting and replying only with use or manage in an active conversation. Offer editing, reacting and deletion when the message says the caller can do each. Let callers remove their own reactions. Keep archived conversations and threads readable</must>
<then>a direct conversation has a topic and no name. Only a group offers membership changes. A member can leave, and the creator can remove others</then>
</rule>

<rule id="message_entry" refs="system.server">
<should>give the message and reply fields short prompts and a visible send command. Keep instructions about Markdown available on request</should>
</rule>

<rule id="conversation_timeline" refs="system.server">
<must>show messages and replies in time order, with the author, Markdown text and a way to open the message. Keep the place of a deleted message and its thread. Open replies by the root message, including from a reply, and offer the reply form only when the root still accepts replies. Open an attachment by its blob id</must>
</rule>

<rule id="hosts_views" refs="system.server">
<must>author in `rookery.hosts` a main view whose commands are a link to the view `add`, and forms of `invite`, `rollout` and `update_rookeryd`, and whose body is a collection of the idempotent read `watch`, drawn as a table of each host's name, state, type, version and last contact, keyed by its id, dropping a removed host, opening the view `host` and offering `apply` as each entry's primary command; a view `host`, whose input is a `HostId`, that is a record of `get` in groups, with the commands `apply` as the primary one, a check by `apply`, a form of `run_action`, a form of `update` that starts from the host as `get` gives it, `remove`, destructive, confirmed and back to the main view, each with the host set from the input, and links to the host's own facet and its profile; and views `add` and `confirm`, by which a person probes an address, reads the host's key and adds it with that key, then follows the job</must>
<then>in the fleet, in a project and on a host record, offer apply and check for online hosts the caller manages. Offer live actions and the link to the host's own workspace only while the host is online and the caller can use it. Keep the record and its links to jobs, activity and access when the host is offline</then>
</rule>

<rule id="host_invitation" refs="system.server">
<must>offer features with defaults or with configuration, labels and expiry in the host invitation. Accept a download address with its checksum and an account for the first boot</must>
</rule>

<rule id="host_connections" refs="system.server">
<must>offer direct links to the host's terminal and desktop on its record, its inventory entries and its machine, each only when the host says the caller can open it. When the host is online but its workspace is unavailable, show the problem and remedy once and omit the workspace link. Offer the host's profile from the machine. Show the machine's provisioner once in its details. Keep Run a command visible on the machine, including one without a host. Where the machine has no host, explain how to enable a terminal and a shared desktop at creation</must>
</rule>

<rule id="host_view_set" refs="system.server">
<must>author in `rookery.host` a workspace with a main overview and pages for Terminals, Files, Journal, Units, Processes, Network, Docker, Applies and Activity, that draws each of the facet's methods as a form, a record or a collection, and the views `session`, which acts on one terminal session, `path`, which lists and changes a folder, and `desktop` and `terminal`</must>
<then>a person reaches a host's status, power, updates, terminals, files, logs, units, processes, network, containers and applies from a client that runs no code</then>
</rule>

<rule id="host_views_follow_features" refs="system.host_daemon">
<must>publish the host's facet with a navigation node for a feature only while the feature is applied on the host, the Docker node while `docker/engine` is and the desktop node while `workstation/desktop` is, and publish the facet again when an apply changes that</must>
<then>no page of a host's navigation opens on calls that fail for want of a feature the host lacks</then>
</rule>

<rule id="machine_creation" refs="system.server">
<must>offer Create machine from the full list and from a space's machine list, binding the space only in the latter. Offer a choice of provisioner, say how to get one if none is available, ask for its settings from the arguments struct of its createMachine input in all three forms, and let the person use the provisioner's defaults and leave the host unset. In all three forms show the profile choice before the engine settings. Leave joining off until a person chooses a host type. Offer compatible features with their configuration, role overrides, a host name and labels. Draw these from the current catalogue. Open the returned job. Offer host profiles from the provisioners list so a person can configure a machine engine</must>
</rule>

<rule id="engine_setup" refs="system.server">
<must>offer the hub's provisioners from each machine list. From there offer adding a host and configuring a host profile, even without any machines or provisioners. Show the provisioner types each feature offers on a nest</must>
</rule>

<rule id="machine_setup" refs="system.server">
<must>after creation from the full list, a space or a provisioner, open the returned job inline in the view `created`. Link from there to the machine, and to its host when the result names one. Offer Start on stopped machines and Stop on running machines. On the machine itself open Access for its resource address. Offer the profile in the host header</must>
</rule>

<rule id="machines_views" refs="system.server">
<must>author in `rookery.machines` a main view that is a form of `create`, with the new machine's job opened, and a collection of `list`, drawn as a table of each machine's name, state, provisioner and address, opening the view `machine`, with `start`, `stop` and `destroy`, the last two confirmed, on each entry; a view `machine`, whose input is a `MachineId`, that is a record of `get` and a collection of `logs` laid out as a log, with the commands `refresh`, `retry`, forms of `set_power` and `exec`, and `destroy`, destructive, confirmed and back to the main view, each with the machine set from the input; and a view `of-provisioner`, whose input is a `ProvisionerId`, that lists the machines that provisioner made</must>
</rule>

<rule id="provisioners_views" refs="system.server">
<must>author in `rookery.provisioners` a main view that is a collection of `list`, opening the view `provisioner`, with `check` on each entry; and a view `provisioner`, whose input is a `ProvisionerId`, with a link to the creation form in `rookery.machines` bound to this provisioner, and separate links to its machines and its own facet</must>
</rule>

<rule id="jobs_project" refs="system.server">
<must>keep the space's Jobs place and open `of-space` on `rookery.jobs` with that space's id. Name its keyed, paged collection of `list` with the space set from that input. Use a compact list of the jobs by kind, with their subjects and states. Offer Manage links, open a job by id and offer the same confirmed retry and cancel as on the main jobs list, according to the caller's access and the job's state</must>
<then>a client may show this queue directly in Jobs without fetching the jobs of each linked resource separately</then>
</rule>

<rule id="jobs_views" refs="system.server">
<must>author in `rookery.jobs` a main view with a collection of `list`, filtered by state, kind, subject and creator, drawn as a table of each job's kind, subject, state, creation and start, titled by its kind, opening the view `job`, with `retry` and `cancel`, confirmed, on each entry; and a view `job`, whose input is a `JobId`, that is a record of `get`, a collection of its steps, a collection of the log lines `watch` streams, laid out as a log, and the jobs it started. Key lines by sequence. Bind `follow` to `after` and the progress event's counts and note. Offer `log` and, for a caller who can control the job, a confirmed retry of a failed or cancelled job or a confirmed cancel of a queued or running one. Open the new job after a retry</must>
</rule>

<rule id="profiles_views" refs="system.server">
<must>author in `rookery.profiles` a main view that opens a host's profile from its host state or by choosing a name from the caller's paged list of hosts and lists the catalogue's features and the host types; a view `profile`, whose input is a `HostId`, that shows the profile, puts it, checks it, sets and clears a feature's secret, links to the feature's configuration and the host, and lists the profile's revisions; and a view `revision`, whose input is a profile at a revision, that shows it and restores it</must>
</rule>

<rule id="profile_packages" refs="system.server">
<must>offer Packages on a host profile. For each selectable set, show what the profile selects and open an editor with the current choices checked. Offer searchable choices with ids and default markers, fields for extra names by source and a link to the package catalogue. Bind the host, field, revision and catalogue to the save. Show the sources to search and identify the host, any note from the search and whether the results came from the catalogue</must>
</rule>

<rule id="profile_feature" refs="system.server">
<must>name the host on its profile. Show the labels and saved overrides of enabled features in apply order. Keep the profile open while editing features or role settings in a sheet. Offer Edit features there, grouped with Role settings by the inline `editors` view of `rookery.featureconfig` with the host's id. Read its selection, revision and settings on opening. Offer the features for that type with their names and typed fields. Warn that removing features clears their secrets. Bind the revision on save and return to the same profile</must>
</rule>

<rule id="profile_role" refs="system.server">
<must>show the saved role overrides under their catalogue labels and offer Role settings on a host's profile. Bind the host and revision and ask for the settings declared for its type, with their titles, help, choices and existing overrides. Return to the same profile on save. Let a person change the type or check the profile while keeping its features and role settings, and keep the full profile form as an advanced command even when no feature has a configuration</must>
</rule>

<rule id="plugins_views" refs="system.server">
<must>author in `rookery.plugins` a main view that offers only Folder, Git and Release when adding a source, uploads and checks a source, lists the installed plugins with turning them on and off and uninstalling them, and lists the sources, opening the view `source`; and a view `source`, whose input is a `SourceId`, that reviews, installs, accepts, checks, sets, trusts and removes it and lists its plugins with a search and paging</must>
</rule>

<rule id="services_views" refs="system.server">
<must>author in `rookery.services` a main view of the services, and views `service`, `revision` and `volumes`: the service's record with deploy, rollback, start, stop, restart, terminal, rename and remove, its containers, logs and revisions; a revision, with the spec put from the one shown and rolling back to it; and a host's volumes, created, updated, removed and pruned</must>
</rule>

<rule id="server_views" refs="system.server">
<must>author in `rookery.server` a main view of tabs for the server's health, its version and upgrades, its backups, and its address, each command that changes the server confirmed and opening its job; and in `rookery.release`, `rookery.local` and `rookery.catalogue` a main view of the release and its automatic updates, the machine's server state and enrolling it as a host, and the catalogue's features with a search and filters</must>
</rule>

<rule id="views_tested_as_values" refs="system.server">
<must>check each authored view as a value, by the views its tree compiles to and the calls each of its elements leads to, with no browser</must>
</rule>
