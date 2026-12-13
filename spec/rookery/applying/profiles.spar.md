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

<rule id="typed_config" refs="system.server">
<must>publish the facet `rookery.featureconfig` beside `rookery.profiles`, with the method `set` that sets one feature's configuration in a host's profile as a new revision and answers the revision, taking the configuration as a variant of the union `FeatureConfig`, one variant for each installed, enabled feature that has a configuration, of the feature's own configuration type and titled and described as the feature is, so that a client draws a form typed to the feature; hold it at the access `set` needs, which is manage on the host</must>
<then>let a caller omit a top-level configuration field that declares a default. Keep the feature’s own schema intact and use its default when applying the profile</then>
</rule>

<rule id="typed_config_follows_plugins" refs="system.server">
<must>publish the facet again when a plugin is installed, upgraded, turned on or off or removed, and on a new link to the hub, in the major version it is in while the hub takes the new content as a compatible successor and in the next major version when it does not, from `1.0.0` on, carry the hash of its content in the annotation `rookery.content`, which tells a change from none, and withdraw it while no feature has a configuration</must>
<rationale>a facet's schema only grows within a major version and the set of features does not, so a feature that goes starts the next one; the version a person reads in a client stays a small number that counts breaks, and the content's hash is not part of it</rationale>
</rule>

<rule id="typed_config_put_kept" refs="system.server">
<must>leave `put` as it is for every client that sends the whole profile</must>
</rule>

<rule id="package_sets" refs="system.server">
<must>let `rookery.profiles.packageSets` list the package selections of the role and each enabled feature on an applicable host. Derive each selection from the field’s declared sources, defaults and groups, the catalogue and its saved overrides. Include eligible recipes of the owning plugin and saved ids outside the catalogue. Identify the selected packages and defaults. Show no selections for a managed host</must>
<then>`savePackages` needs manage on the host. Require the revision and the same catalogue choices. Reject ids outside the offered choices. Keep the current selection when it is omitted. An explicit empty list clears it. Add extra apt, npm and pipx names for sources the field allows after making the selection. Save the difference from the defaults in that field alone, keep unchanged overrides and the other fields, and leave application to a separate call</then>
</rule>

<rule id="edit_features" refs="system.server">
<must>let a caller read the current feature selection and its explicit settings in `FeatureConfig.getFeatures`. Use the host’s profile type and revision. Let a manager save the selection with `saveFeatures` against that revision and catalogue. Reject a stale revision or catalogue and incompatible feature selections. Use the installed features’ configuration types. Presence includes a feature, even with no settings. Absence removes it. Preserve role settings, features outside the editor and the order of retained features. Check the result as a profile before saving</must>
</rule>

<rule id="typed_role" refs="system.server">
<must>offer `getRole` and `saveRole` in `rookery.featureconfig` at the access of reading and saving a profile. Read the host's current profile type, revision and explicit overrides typed from the role's Settings. Require manage on that host and the revision read to replace those overrides. Validate and save a new profile revision without changing its type or features or applying it. Leave omitted settings to their defaults</must>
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
