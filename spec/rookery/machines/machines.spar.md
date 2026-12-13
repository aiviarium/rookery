# Provisioners and machines {#machines}

<term id="provisioner">
A facet of the nest that offers it, implementing `rookery.provisioner@1`: containers or
virtual machines on an engine the nest runs.
</term>

<term id="machine_resource" aliases={["machine resource"]}>
The [resource](#storage.access.resource) a machine's grants, jobs and space links name it by: `machine://` and its id as 32 lower-case hexadecimal digits.
</term>

<rule id="typed_create" refs="system.host_daemon">
<must>take a machine kind's create arguments as the input struct of a create method the provisioner facet adds, so a capability is a method that exists</must>
</rule>

<rule id="arguments_checked" refs="system.hub">
<must>check a machine's create arguments against the provisioner facet's struct before the job starts</must>
</rule>

<rule id="provisioner_defaults" refs="system.host_daemon">
<must>default a provisioner's machine arguments from the offering feature's config on that host, such as the Incus pool, network and images and the Docker image and runtime, and let a machine's own arguments override them</must>
</rule>

<rule id="provisioners_not_registry" refs="system.server">
<must>list provisioners from the hub's facets that implement the interface, with the caller's level, and store only machines and the facet that holds each</must>
</rule>

<rule id="machine_joins" refs="system.host_daemon">
<must>give a new machine the nest's own program and a one-time invite through the engine's API, have it join, and apply its profile</must>
</rule>

<rule id="machine_console" refs="system.host_daemon">
<must>run Docker machines without privileged mode or physical devices, with private network and cgroup namespaces, and refuse to start or adopt an old privileged container</must>
<then>the machine image boots to the multi-user target with graphical login disabled, and a workstation serves its desktop on a virtual display</then>
</rule>

<rule id="machine_link_unprivileged" refs="system.host_daemon">
<must>ask the engine for no TUN device, no added capability and no privileged mode for a machine to link to the hub, which it does over its ordinary outbound network</must>
<then>a provisioner asks for privileges only where the machine kind needs them for something else, and says so in its description</then>
</rule>

<rule id="earlier_machines_kept" refs="system.host_daemon">
<must>leave the machines it made before as they are, devices and profiles included, and give machines it makes no TUN device or network profile of their own</must>
</rule>

<term id="machine_state" aliases={["machine state"]}>
Where a machine stands for its callers: `creating`, `running`, `failed` or `removing`, which
Rookery decides, or a state its provisioner reports, such as `stopped`.
</term>

<rule id="created_as_creating" refs="system.server">
<must>store a new machine in the state `creating` before its create job is enqueued, so that it is listed from the moment `create` answers</must>
</rule>

<rule id="lifecycle_from_jobs" refs="system.server">
<must>report a machine as `creating` while its create job is queued or runs, and as `removing` while its destroy job is</must>
</rule>

<rule id="failed_state" refs="system.server">
<must>report a machine as `failed` when its create or destroy job failed or stopped before it finished, and keep it so until it is retried or destroyed</must>
<then>a machine whose host did not join is never reported as running</then>
</rule>

<rule id="made_state" refs="system.server">
<must>report a machine whose create job succeeded with the state its provisioner last reported</must>
</rule>

<rule id="failure_as_problem" refs="system.server">
<must>keep why a machine failed as its problem, a failure whose detail has a stable reason, a short message for people, whether a retry may help and what to do next</must>
</rule>

<rule id="raw_output_in_log" refs="system.server">
<must>write a failed step's raw output and the provisioner's own error to the job's log, and keep them out of the machine's problem</must>
</rule>

<rule id="failed_keeps_resources" refs="system.server">
<must>keep the engine's machine and the host record of a failed machine, so that its log stays readable and a retry can go on, and report them as its engine id and its host</must>
<then>destroying a failed machine removes what its failed job left</then>
</rule>

<rule id="join_failure_revokes" refs="system.server">
<must>revoke a machine's one-time invite when its join fails</must>
</rule>

<rule id="machine_retry" refs="system.server">
<must>repeat the failed work of a failed machine as a job when `rookery.machines` is asked for `retry`, which needs `manage` on it, and refuse a machine that has not failed or has a job running</must>
</rule>

<rule id="initial_profile" refs="system.server">
<must>let a caller choose a host type and its configuration at creation instead of supplying a host. Use the machine name by default. Accept only one way to request a host. Check the role settings and installed features for that type before writing a host or a machine. Keep explicit overrides and put dependencies before the features that need them. Store the profile before queuing the job</must>
<then>without either choice the machine has no host. The feature configuration facet offers the same check without creating resources</then>
</rule>

<rule id="create_in_space" refs="system.server">
<must>when `create` names a space, link the new machine to it before the job is queued, under the same `manage` check as `Spaces.link`. If linking fails, leave no machine, host or job. If queuing fails, remove the link too. Without a space create the machine without a link</must>
<then>the machine appears in that space and in the full list as soon as the call succeeds, with the same grants as one created without a space</then>
</rule>

<rule id="machines_in_spaces" refs="system.server">
<must>answer, when `rookery.machines` is asked for `list` with a `space`, only the machines the caller may view whose [resource](#machines.machines.machine_resource) is [linked](#projects.spaces.link) to that space, and refuse with `not_found` a space the caller may not view; show on every machine the spaces it is linked to that the caller may view; and drop a machine's links when it is destroyed</must>
</rule>

<rule id="retry_skips_done_steps" refs="system.server">
<must>skip, when a create job runs again, each step that is done already: an engine machine that still exists, a host that has joined and an apply that succeeded</must>
</rule>

<rule id="no_automatic_retry" refs="system.server">
<must_not>retry a failed machine without a caller asking for it</must_not>
</rule>

<rule id="endpoints_streamed" refs="system.host_daemon">
<must>dial a machine's endpoints itself and hand them to the caller as byte streams through the hub</must>
</rule>

<rule id="machine_destroy" refs="system.server">
<must>destroy a machine through the provisioner that made it and forget it, removing its host too when it has one, as a job, when `rookery.machines` is asked for `destroy`, which needs `manage` on it; a machine that is gone already is a success, a failed machine is destroyed like any other, and a machine with a job running is refused</must>
</rule>

<rule id="machine_set_power" refs="system.server">
<must>start or stop a machine through the provisioner that made it, as a job, when `rookery.machines` is asked for `set_power`, which needs `use` on it, and refuse a machine with a job running</must>
</rule>

<rule id="machine_power_kept" refs="system.host_daemon">
<must>start a machine again when its engine starts, as after the nest rebooted or its container was made again, unless it was stopped: an Incus instance by its last state, a Docker container by the restart policy `unless-stopped`</must>
</rule>

<rule id="machine_refresh" refs="system.server">
<must>ask the provisioner what a machine is doing now and store its state, address and endpoints, when `rookery.machines` is asked for `refresh`, which needs `view` on it; a machine with no engine id is answered unchanged</must>
</rule>

<rule id="machine_exec" refs="system.server">
<must>run a command in a machine as root through its engine for at most two minutes and answer its exit status, standard output and standard error, when `rookery.machines` is asked for `exec`, which needs `manage` on it; it refuses an empty command and a provisioner that is not at the hub</must>
</rule>

<rule id="provisioners_at_hub" refs="system.server">
<must>list the facets at the hub that implement `rookery.provisioner` and that the caller may view, each with its type, host, own name and description, how many machines it made and the caller's level on it, and answer for `check` whether one named facet's engine can be used now, when `rookery.provisioners` is asked, which needs `use`; a facet the caller may not view, or the hub has not got, is not found</must>
</rule>

<rule id="rookery_machines_machines_methods" refs="system.server">
<must>offer each `Machines` method of `rookery.machines` as its declaration gives it: `connect` at `use` answers a byte stream to one of a machine's endpoints, dialed from its nest; `create` at `use` makes a machine with a provisioner, as a job; `get` at `use` answers one machine; `list` at `use` answers the machines the caller may view; `logs` at `use` answers a machine's console or log: its last lines, then what follows; `retry` at `use` repeats the failed work of a failed machine, as a job</must>
</rule>

<rule id="rookery_provisioner_provisioner_methods" refs="system.host_daemon">
<must>offer each `Provisioner` method of `rookery.provisioner` as its declaration gives it: `bootstrap` at `use` pushes the rookery binary into a new machine through the engine and runs rookery host join; `describe` at `use` answers what the provisioner is; `destroy` at `use` destroys a machine; `exec` at `use` runs a command in a machine and streams its output; `list` at `use` answers every machine the engine holds with these labels; `logs` at `use` answers a machine's console or log: its last lines, then what follows; `set_power` at `use` starts or stops a machine; `status` at `use` answers what a machine is doing now, with its address and endpoints</must>
</rule>

<rule id="rookery_provisioners_provisioners_methods" refs="system.server">
<must>offer each `Provisioners` method of `rookery.provisioners` as its declaration gives it: `list` at `use` answers the provisioner facets at the hub the caller may view</must>
</rule>
