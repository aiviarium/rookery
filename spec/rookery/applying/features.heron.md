# Feature facets and actions {#features}

<rule id="feature_facets" refs="system.host_daemon">
<must>publish, after an apply that succeeds, one facet `host.<id>.f2.<plugin>.<feature>` per applied feature, implementing `rookery.feature@1` with the feature's state, its actions and the types and sigils reachable from those actions, never its `Config`, and the annotation `rookery.feature` naming `<plugin>/<feature>`</must>
<then>configuration changes can't affect wire compatibility, and `.f2.` serves as a one-time cutover from earlier `max+1` numbering after which old `.f.` facets simply disappear as hosts update</then>
</rule>

<rule id="feature_id_ranges" refs="system.host_daemon">
<must>assign feature-defined type, sigil, service, method and error IDs from fixed ranges starting at 1000, while `rookery.feature@1` stays below 1000</must>
<then>growing `rookery.feature@1` never renumbers a feature's own IDs</then>
</rule>

<rule id="feature_facet_version" refs="system.host_daemon">
<must>publish each composed feature facet at the plugin's own version, and remove and re-add the facet when a major version change occurs</must>
<then>a live major upgrade allocates a fresh facet ID rather than failing schema compatibility on the previous major facet</then>
</rule>

<rule id="discover_by_interface" refs="system.client">
<must>find feature facets by the `rookery.feature` interface they implement, never by facet name</must>
</rule>

<rule id="shared_definitions" refs="system.host_daemon">
<must>keep everything about the host out of a feature facet's definition, so identical features on many hosts share one definition and differ only by name</must>
</rule>

<rule id="actions_are_methods" refs="system.host_daemon">
<must>offer each action of a feature as a method of its facet, whose input is a typed struct and whose output is a line stream, or a byte stream for one that runs in a terminal</must>
</rule>

<rule id="action_runs_script" refs="system.host_daemon">
<when>an action is called</when>
<must>run the feature's script as the agent account, or as root for an action that requires `manage`, with the action's name and its input's fields in their order as arguments, stream its output, and fail the call with failed precondition after the output when the script exits non-zero</must>
</rule>

<rule id="action_environment" refs="system.host_daemon">
<when>an action is called</when>
<must>give its script the names of the agent account and of its home folder in `ROOKERY_AGENT` and `ROOKERY_AGENT_HOME`, whichever account runs it</must>
</rule>

<rule id="action_temp_dir" refs="system.host_daemon">
<when>an action is called</when>
<must>give its script a temporary folder of its own as `TMPDIR`, made under `/var/lib/rookery/tmp`, which is root's and mode 0711, owned by the account that runs the script and removed when the script ends, so that nothing Rookery runs writes to the agent account's home</must>
</rule>

<rule id="action_results" refs="system.host_daemon">
<must>let an action declare a result kind, `status`, `table` or `link`, whose method takes its input and answers one value rather than a stream: `status` as a struct of a `state` of `ok`, `warning`, `error` or `off`, a `summary` and `details` of a `label` and a `value`; `table` as `columns` and `rows` of text; and `link` as a `url` and a `label`; and refuse a plugin whose action declares both a result kind and a terminal</must>
<then>a client draws a feature's state as one status, its list as a table and a link as one, instead of reading lines</then>
</rule>

<rule id="action_result_output" refs="system.host_daemon">
<when>an action declares a result kind</when>
<must>run its script as any action does, send its standard error to the host's log, and answer exactly one JSON document of that kind's shape from its standard output as the method's value; fail with failed precondition `feature.bad_result`, naming the first 200 bytes, when that is not the document, `feature.result_too_large` when it is over 1 MiB, and `feature.action_failed` when the script exits non-zero</must>
</rule>

<rule id="action_roles" refs="system.host_daemon">
<must>let an action declare at most one role, `status`, `account`, `signIn` or `update`, keep at most one action of each role in a feature and refuse a plugin that has two, require the `status` result kind of the `status` and `account` roles and refuse a plugin that gives them another, and keep the meanings: `status` is the feature's state, shown in the feature and not as an action row; `account` is who is signed in and `signIn` the action that signs in, shown together as one sign-in control; and `update` updates the tool</must>
</rule>

<rule id="hidden_actions" refs="system.host_daemon">
<must>keep an action declared hidden callable, such as one a field's choices name, and not list it as an action</must>
</rule>

<rule id="action_jobs" refs="system.server">
<must>let an action declare `job`, as `rookery.job: true`, and refuse a plugin whose action declares both `job` and a terminal or a result kind; run such an action as a server job of kind `hosts.action` on the subject `host://<id>` with a timeout of one hour, whose log is each line the action streams and which fails with the action's error; start it when `rookery.hosts` is asked for `runAction`, and follow it from `rookery run`, printing its log and exiting non-zero when it fails, or print its id and return with `--detach`</must>
<then>an action that takes minutes keeps running when the client's call ends or its connection drops</then>
</rule>

<rule id="action_states" refs="system.host_daemon">
<must>answer each feature's state with its actions as `actions`, in the feature's declared order, each as an `ActionState` with its `name`, whether it is `available` and, when it is not, the `reason`: list every action except a hidden one, and mark an action unavailable, with the reason `the feature's script is missing: apply the host again`, when the feature's script is missing, and available otherwise</must>
</rule>

<rule id="account_seen" refs="system.host_daemon">
<must>keep in memory the last result of the feature's `account` role action, once it has decoded successfully since the host daemon started, and answer it in the feature's state as `account`, with its `state`, its `summary` and when it ran, absent until that action has run since then, so a client chooses between the account and the sign-in action; no action's availability depends on it</must>
</rule>

<rule id="action_facet_discovery" refs="system.client">
<must>find a feature's facet by the `rookery.feature` interface it implements and the `rookery.feature` annotation that names `<plugin>/<feature>`, never by facet name</must>
</rule>

<rule id="dynamic_choices" refs="system.host_daemon">
<must>offer a field's choices from the output lines of the action of the same feature it names, once the feature is applied</must>
</rule>

<rule id="provisioner_offers" refs="system.host_daemon">
<must>publish `host.<id>.prov.<plugin>.<type>`, after an apply that succeeds, for each type a feature offers that the host has a ready engine for, and no other</must>
<then>an engine that can't run virtual machines offers none</then>
</rule>

<term id="feature_service" aliases={["feature service"]}>
A long-running program declared by a feature that the host daemon runs over standard input and
output as the Sparrow client, publishing its facets under the host's node while the feature is
applied.
</term>

<rule id="feature_service_facets" refs="system.host_daemon">
<must>run each applied feature's [feature service](#applying.features.feature_service) as its chosen account (`agent` by default, or `root`) over standard input and output, publish each declared facet as `host.<id>.svc.<plugin>.<feature>.<name>` under the host's grants, forward every call with the caller's principal, groups and context as set by the hub, and allow the service to call the host's own facet over the same pipe as its account</must>
</rule>

<rule id="service_uses" refs="system.host_daemon">
<must>offer a feature's service each facet of the hub that implements an interface its definition lists in `uses`, under the hub facet's own name, pass the service's calls on to the hub as the host's node with their deadline, credit and context, follow the hub's facets as they come and go, and offer nothing else of the hub</must>
<then>a plugin's service can use the hub's other services, and only those its feature declares; `rookery.vcs` is the one Rookery interface a service may use, and only its own host's facet</then>
</rule>

<rule id="feature_service_environment" refs="system.host_daemon">
<must>start each [feature service](#applying.features.feature_service) with `ROOKERY_FEATURE` set to `<plugin>/<feature>`, `ROOKERY_NODE` to the host's node and `ROOKERY_CONFIG` to the feature's config as one JSON object: a key for each field the last good apply recorded, with the profile's values and the defaults of the fields it left out, no key for an optional field without a value, and never a field marked secret</must>
<then>one command serves every host, and a service reads what differs from its config</then>
</rule>

<rule id="feature_service_interfaces" refs="system.host_daemon">
<must>publish a [feature service](#applying.features.feature_service) facet that claims an interface only once the hub holds that interface document, logging any refused claim and continuing with the remaining facets</must>
</rule>

<rule id="feature_service_lifecycle" refs="system.host_daemon">
<must>start each [feature service](#applying.features.feature_service) after a successful apply and on daemon restart, withdraw its facets and restart it with backoff from 1 second up to 1 minute when it exits, restart it when an apply changes its command, account, facets, the feature's config or the plugin version, and stop its process group with `SIGTERM` then `SIGKILL` after 5 seconds when the feature is no longer applied or the daemon stops</must>
</rule>

<rule id="rookery_feature_feature_methods" refs="system.host_daemon">
<must>offer each `Feature` method of `rookery.feature` as its declaration gives it: `state` at `use` answers what the host's last apply made of the feature</must>
</rule>
