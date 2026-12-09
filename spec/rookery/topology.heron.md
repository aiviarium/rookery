# Nodes, facets and calls {#topology}

Rookery speaks only Sparrow. Every capability is a facet on one of two kinds of node, and a
facet's name says where it comes from: the machine's node first, then what is inside it.

| Node                     | Its facets                                                                                     |
| ------------------------ | ---------------------------------------------------------------------------------------------- |
| `rookery`                | The domain: `rookery.hosts`, `.profiles`, `.provisioners`, `.machines`, `.plugins`, `.access`, `.release`, `.console` |
| `rookery`                | The shared services: `rookery.jobs`, `.secrets`, `.audit` |
| `host.<id>`              | The host itself, `host.<id>`; one `host.<id>.f2.<plugin>.<feature>` per applied feature; one `host.<id>.svc.<plugin>.<feature>.<name>` per feature service facet; one `host.<id>.prov.<plugin>.<type>` per offered provisioner |

<term id="host_id" aliases={["host id"]}>
A host's identity: 32 lower-case hexadecimal digits that never change, unlike its name.
</term>

<rule id="one_node_per_machine" refs={[system.server, extensible]}>
<must>open no Sparrow node but `rookery` on the server and `host.<id>` on each host</must>
<then>a facet's name tells a caller which machine serves it</then>
</rule>

<rule id="identity_from_call" refs={[system.server, api_first]}>
<must>take the caller's identity from the call's context, never from a parameter</must>
</rule>

<rule id="no_assumed_client" refs={[system.server, api_first]}>
<must_not>answer a call with a prompt, a redirect or an instruction to open a link</must_not>
<then>a script, an agent and a console get the same answers</then>
</rule>

<rule id="long_work_is_a_job" refs="system.server">
<must>answer a call that starts long work with a job id at once, and report the work's progress, log and result through `rookery.jobs.watch`</must>
</rule>

<rule id="status_errors" refs={[system.server, api_first]}>
<must>report every failure as a Sparrow status code with an error detail that says what to do next</must>
</rule>

<term id="error_detail" aliases={["error detail"]}>
The typed detail of a Rookery error or failure: a stable dotted reason such as
`machine.join_failed`, a message for people, whether trying again unchanged may succeed, and
what to do next when there is something.
</term>

<rule id="detail_on_every_error" refs="system.server">
<must>give an error that has no more specific detail an [error detail](#topology.error_detail), with the core status's name as its reason when nothing more specific is known</must>
<then>a client can show every error by its reason without parsing its text</then>
</rule>

<rule id="detail_in_failures" refs="system.server">
<must>carry an error detail in every failure a job or a record reports, such as a job's failure and a machine's problem</must>
</rule>

<rule id="clean_messages" refs="system.server">
<must_not>put Sparrow's protocol prefixes, stack traces or secrets into an error's message or its error detail</must_not>
</rule>

<rule id="daemon_error_detail" refs="system.host_daemon">
<must>give its own errors an error detail as the server does, with no protocol prefix, stack trace or secret in it</must>
</rule>

<rule id="raw_detail_in_logs" refs="system.server">
<must>write the raw output of a failed command or engine call to the log of the job that ran it</must>
</rule>

<rule id="console_aggregates" refs={[system.server, api_first]}>
<must>keep aggregates that only a user interface needs in `rookery.console`, and let nothing else depend on them</must>
</rule>

<rule id="control_path" refs={[system.server, survives_failures]}>
<must>carry control, applying, provisioning, profiles and roll-outs, from a client through the hub to the server, which calls the host as `node:rookery` with the caller's context, so the hub checks both</must>
</rule>

<rule id="data_path" refs={[system.hub, survives_failures]}>
<must>carry data paths, terminals, files, logs, port forwards and feature actions, from a client through the hub to the host directly, never through the server</must>
<then>a restart of the server drops none of them; the server decides who may use them through the grants it writes</then>
</rule>

<rule id="contract_conformance" refs={[system.server, extensible]}>
<must>publish every facet with the interface document it implements, and declare no method it has no handler for</must>
</rule>
