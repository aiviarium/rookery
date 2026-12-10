# Profiles and applying {#profiles}

<term id="profile">
A numbered revision of what a host should be: its [host type](#hosts.hosts.host_type), the
role's settings and a list of feature instances, each a value of its feature's
configuration type. A host without one has revision 0, from its type.
</term>

<term id="feature">
What a plugin adds to a host: packages, tasks, units and a script, a typed configuration,
actions and the provisioner types it offers.
</term>

<rule id="apply_on_host" refs="system.host_daemon">
<must>apply a host on the host itself, from a bundle the server streams to it, and stream the run's output back as the job's log</must>
</rule>

<rule id="profile_revision" refs="system.server">
<must>answer a host's profile as it was at the revision a call names, when `rookery.profiles` is asked for `get_revision`, which needs `use` on the host, and answer not found for a revision it has not got</must>
</rule>

<rule id="profile_history" refs="system.server">
<must>answer the revisions of a host's profile, newest first, from before the revision a call names or from the newest when it names none, at most the number it asks for, 100 by default and 1000 at most, each with its number, when and who made it, when `rookery.profiles` is asked for `history`, which needs `use` on the host</must>
</rule>

<rule id="profile_restore" refs="system.server">
<must>store a new revision whose host type, features and settings are those of the revision a call names, made by the caller, when `rookery.profiles` is asked for `restore`, which needs `use` on the host; keep the current secret values of features it still lists and forget the others; answer not found for a revision it has not got; not apply it</must>
</rule>

<rule id="profile_revisions_kept" refs="system.server">
<must>keep at least the newest 50 revisions of each host's profile and the revision last applied to it, may forget older ones, and keep them in the state so they go with its backups</must>
</rule>

<rule id="profile_catalogue" refs="system.server">
<must>answer the host types, the role's settings and the installed plugins' features with what each installs and the facet a client draws its form from, when `rookery.profiles` is asked for `catalogue`, which needs `use`</must>
</rule>

<rule id="config_checked" refs="system.server">
<must>check a profile's feature values against each feature's configuration type, filling every declared default, and report problems at the fields they concern</must>
</rule>

<rule id="rollout_batches" refs="system.server">
<must>roll a profile out to at most four hosts at a time, each as a job of its own under the roll-out</must>
</rule>

<rule id="no_dropped_provisioner" refs="system.server">
<must>refuse an apply that would remove a provisioner that machines still use</must>
</rule>

<rule id="secrets_sealed" refs="system.server">
<must>keep the value of each of a feature's declared secrets sealed with the server's key, apart from the profile and its revisions, and forget it when the profile no longer lists the feature or the host is removed</must>
</rule>

<rule id="secrets_not_returned" refs="system.server">
<must>answer a read of a profile, one of its revisions, a check or a write with only the names of a feature's declared secrets that have a value, in a field added to the feature's use, and never a secret's value, to any caller and at any access level</must>
</rule>

<rule id="secrets_written" refs="system.server">
<must>set a feature's declared secret with set_secret and forget it with clear_secret on rookery.profiles, refuse a name the feature doesn't declare and a feature the host's profile doesn't list, and take no secret value from a profile write</must>
</rule>

<rule id="secrets_delivered" refs="system.server">
<must>deliver a feature's declared secrets with the apply, from the seal into the feature's task variables over the apply's own request and nowhere else, and keep them out of the host's record, every facet's state, a feature service's `ROOKERY_CONFIG`, and every log, job result and event</must>
</rule>

<rule id="secrets_as_files" refs="system.host_daemon">
<must>write each declared secret that names a file and has a value to that file on the host before the feature's tasks, owned by the agent with the declared mode, 0600 by default, giving a folder under the agent's home to the agent, a missing folder elsewhere to root as 0755, leaving an existing folder elsewhere unchanged, and remove that file on the next apply while the secret has no value</must>
</rule>

<rule id="rookery_profiles_profiles_methods" refs="system.server">
<must>offer each `Profiles` method of `rookery.profiles` as its declaration gives it: `check` at `use` answers what is wrong with a profile; an empty list means it is valid; `get` at `use` answers a host's current profile; `put` at `use` stores a new revision of a host's profile; `restore` at `use` stores a revision that restores an earlier one; `set_secret` and `clear_secret` at `use` set and forget a feature's declared secret</must>
</rule>
