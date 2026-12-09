# Services {#services}

A service is a container spec that Rookery keeps for one host and deploys there with the
host's container engine. The facet `rookery.services` has three services: `Services` for the
specs and their revisions, `Deploys` for what runs, and `Volumes` for the host's volumes.

<rule id="engine_feature" refs="system.server">
<must>offer services only on hosts whose last successful apply applied the `docker/engine` feature, list those the caller manages from Rookery's own records, so that an offline host is listed too, and refuse a deploy on a host without the feature as a failed precondition</must>
</rule>

<rule id="spec_checked" refs="system.server">
<must>take a service's spec as the interface's typed struct: image, environment, ports, mounts, files and health check, check it before storing it, and report every problem with the path of the field it is in</must>
</rule>

<rule id="spec_revisions" refs="system.server">
<must>store a new service at revision 1, store each changed spec as the next revision, and refuse a change made against a revision that is no longer the latest as a conflict</must>
<then>two people changing one service never overwrite each other's change unseen</then>
</rule>

<rule id="unique_names" refs="system.server">
<must>refuse a service name that another service on the same host already has</must>
</rule>

<rule id="secrets_by_name" refs="system.server">
<must>let a variable of a spec's environment be a literal or the name of a secret in the namespace `rookery.services` of `rookery.secrets`, and hand the engine the secret's value only in the environment of the deploy, never in the files it writes on the host</must>
</rule>

<rule id="ports_bound" refs="system.server">
<must>bind each published port as the spec says, to loopback by default or to every address, and bind a port that a spec binds to the mesh, as earlier releases allowed, to loopback</must>
</rule>

<rule id="deploy_is_a_job" refs="system.server">
<must>deploy a revision, the latest unless the call names one, as a job that renders the spec for the host, makes the named volumes it mounts that the host lacks, pulls images when asked and starts the containers, and relays the host's output as the job's log</must>
</rule>

<rule id="image_pinned" refs="system.server">
<must>run a spec's image at the digest the spec gives, when it gives one, replacing any digest in the image's name</must>
</rule>

<rule id="one_job_per_service" refs="system.server">
<must>refuse a deploy, a rollback, a start, a stop or a restart while another job of the same service runs, as a failed precondition that names that job</must>
</rule>

<rule id="rollback" refs="system.server">
<must>roll a service back by deploying an earlier revision, the one before the deployed one unless the call names one, and refuse a rollback when no earlier revision exists</must>
</rule>

<rule id="start_stop_restart" refs="system.server">
<must>start, stop and restart a deployed service as jobs, and refuse them for a service that was never deployed, saying to deploy it first</must>
</rule>

<rule id="interrupted_deploy" refs="system.server">
<must>fail a job that a server restart interrupted, rather than run it again, and keep its failure with the service</must>
</rule>

<rule id="status_from_host" refs="system.server">
<must>answer a service's status from the containers its host reports, counting a health check that is still starting as not yet failed</must>
</rule>

<rule id="service_levels" refs="system.server">
<must>let a caller with `view` on a service read it, its revisions and its status, `use` read its logs, and `manage` change, deploy, act on and remove it and open a terminal in it, where a caller's level is the highest of its groups' level on `rookery.services`, the grants on `service://<id>` and its level on the service's host, and answer a service the caller may not view as not found</must>
</rule>

<rule id="terminal_in_container" refs="system.server">
<must>open a terminal in a running container of a service with bash where the container has it and sh otherwise, and fail when the service has no running container</must>
</rule>

<rule id="changes_audited" refs="system.server">
<must>record in the audit log the creation of a service, each new revision and each rename</must>
</rule>

<rule id="volumes_from_engine" refs="system.server">
<must>read a host's volumes from its engine at each call, and keep only what the engine can't hold: the owner a volume was made for and whether to keep it when the last service that mounts it is removed</must>
</rule>

<rule id="volume_in_use" refs="system.server">
<must>refuse to remove a volume that a deployed revision of a service mounts, naming those services and saying to remove the mount from them and deploy them</must>
</rule>

<rule id="volume_prune" refs="system.server">
<must>prune only volumes that Rookery made, that no container uses and that no deployed revision mounts</must>
</rule>

<rule id="removed_service_volumes" refs="system.server">
<must>remove with a service the named volumes it mounts that no other service mounts, unless the call says to keep them, or, when it doesn't say, the volume's record does</must>
</rule>

<rule id="rookery_services_deploys_methods" refs="system.server">
<must>offer each `Deploys` method of `rookery.services` as its declaration gives it: `deploy` at `use` renders a revision to a Compose file, resolves its secrets and brings it up on the host, as a job; `logs` at `use` answers a service's container logs, then new lines with follow; `restart` at `use` restarts a service's containers, as a job; `rollback` at `use` deploys an earlier revision, as a job; `start` at `use` starts a service's containers, as a job; `status` at `use` answers how a service is doing, read from its host now; `stop` at `use` stops a service's containers, as a job; `terminal` at `use` answers where and how to open a shell in a service's container</must>
</rule>

<rule id="rookery_services_services_methods" refs="system.server">
<must>offer each `Services` method of `rookery.services` as its declaration gives it: `create` at `use` makes a service at revision 1, not deployed; `get` at `use` answers one service; `hosts` at `use` answers the hosts whose profile holds docker/engine, online or not, that the caller may make services on; `list` at `use` answers the services the caller may view, by name; `put` at `use` saves a new revision of a service's spec; `remove` at `use` takes a service down on its host and forgets it with its revisions, as a job; `revision` at `use` answers one revision; `revisions` at `use` answers a service's revisions, newest first; `update` at `use` renames a service</must>
</rule>

<rule id="rookery_services_volumes_methods" refs="system.server">
<must>offer each `Volumes` method of `rookery.services` as its declaration gives it: `create` at `use` makes a volume labelled as Rookery's on a host; `get` at `use` answers one volume, measured; `list` at `use` answers a host's volumes, by name; `prune` at `use` removes Rookery's volumes on a host that nothing mounts and no service's deployed revision names, and answers their names; `remove` at `use` removes a volume; `update` at `use` changes whether a volume is kept</must>
</rule>
