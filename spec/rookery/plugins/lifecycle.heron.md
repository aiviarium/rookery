# Install, upgrade and uninstall {#lifecycle}

<rule id="review_first" refs="system.server">
<must>evaluate a plugin before installing it and return its definition with its digest, and install or accept only the digest that was reviewed, evaluating again in the job</must>
</rule>

<rule id="stored_definition" refs="system.server">
<must>keep the exact definition installed, with its version, source and commit, and read that stored definition for profiles, catalogues, clients and every apply</must>
</rule>

<rule id="profile_migration" refs="system.server">
<when>a newer commit of a plugin is accepted</when>
<must>check every profile that lists one of its features against the new definition, carry values that no longer fit over with the plugin's migration into a new profile revision, and refuse the upgrade where it has none</must>
</rule>

<rule id="uninstall" refs="system.server">
<must>refuse to uninstall a plugin while a profile lists one of its features, and otherwise remove its grants, record and published interface documents and fail its waiting jobs</must>
</rule>

<rule id="published_interfaces" refs="system.server">
<must>publish an installed and enabled plugin's interface documents to the hub so feature services may claim them and clients may look them up, keep publishing the interface documents of every version an upgrade brought while it remains installed and enabled, and remove them when the plugin is disabled or uninstalled</must>
<then>hosts still running an earlier feature service stay valid after a plugin upgrade until apply updates them</then>
</rule>

<rule id="source_plugins_paged" refs="system.server">
<must>list a source's plugins from its last read, a page at a time with a cursor, filtered by a search text over name, label and description and by whether each is installed, with each one's label, description, version, the features it brings, the permissions it asks for and the version installed</must>
</rule>

<rule id="source_plugins_cheap" refs="system.server">
<must>answer a source's plugin list from what reading the source already found, without evaluating any definition again</must>
</rule>

<rule id="review_parallel" refs="system.server">
<must>review several plugins at once, at most four at a time, and reuse a review for the same source commit and plugin until the source changes</must>
</rule>

<rule id="cli_install_by_name" refs="system.command_line">
<must>let the CLI install plugins named as source/plugin as well as a source followed by plugin names</must>
</rule>

<rule id="rookery_plugins_plugins_methods" refs="system.server">
<must>offer each `Plugins` method of `rookery.plugins` as its declaration gives it: `get` at `use` answers one installed plugin; `install` at `manage` installs reviewed plugins from a source at its commit, as a job; `list` at `use` answers the installed plugins; `review` at `manage` evaluates plugins of a source and shows what installing them would accept; `set_enabled` at `manage` turns a plugin on or off; `uninstall` at `manage` removes a plugin and its grants, and fails its waiting jobs, as a job</must>
</rule>

<rule id="rookery_plugins_sources_methods" refs="system.server">
<must>offer each `Sources` method of `rookery.plugins` as its declaration gives it: `accept` at `manage` moves a source to a newer commit and updates its installed plugins as reviewed, as a job; `add` at `manage` adds a source and reads it, as a job; `check` at `manage` reads sources again for newer commits, as a job; `list` at `use` answers the plugin sources, with the commit each is pinned to and any newer one seen; `plugins` at `use` lists a source's plugins from its last read, a page at a time with a cursor, filtered by a search text over name, label and description and by whether each is installed; `remove` at `manage` removes a source no installed plugin comes from; `set` at `manage` changes whether a git source follows a ref or its releases, in place, and reads it again, as a job; `trust` at `manage` replaces the keys a source trusts; `upload` at `manage` takes a folder source's content from a client, as a tar.gz archive, and reads it as a job</must>
</rule>
