# Storage and secrets {#secrets}

Rookery keeps its own secrets in the same secrets service it offers its features and plugins.

<rule id="sealed_values" refs="system.server">
<must>seal every secret value with AES-256-GCM under a key kept in a file outside the database, name the key by a short id in each sealed value, and bind the value to its row as associated data</must>
<then>a rekey can tell old values from new, and a value copied to another row doesn't open</then>
</rule>

<rule id="reseal_on_rename" refs="system.server">
<when>a secret is renamed or moved to another owner</when>
<must>seal it again for its new row</must>
</rule>

<rule id="secret_keys" refs="system.server">
<must>key a secret by its namespace, its owner, the namespace itself or a person's principal, and its name</must>
</rule>

<rule id="own_namespace_closed" refs="system.server">
<must>refuse every caller, administrators included, access to the secrets of namespace `rookery` through `rookery.secrets`</must>
<then>a host's link credential leaves the server only to that host, and the relay's credential and Rookery's other secrets never leave it</then>
</rule>

<rule id="secrets_never_returned" refs="system.server">
<must_not>return a secret value from any read except to the plugin or part that declared it</must_not>
</rule>

<rule id="secret_delete" refs="system.server">
<must>remove a secret when `rookery.secrets` is asked for `delete`, which needs `use`; only a namespace's owner or an administrator may remove its global secrets, Rookery's own namespace is refused to every caller but Rookery, a person's secrets are not kept at all, and removing one that is not there is no error</must>
</rule>

<rule id="rookery_secrets_secrets_methods" refs="system.server">
<must>offer each `Secrets` method of `rookery.secrets` as its declaration gives it: `get` at `use` answers a secret's value: a global one for its namespace's owner or an administrator, a person's for that person; `list` at `use` answers the secrets the caller may see, without their values; `rename` at `use` gives a secret another name; `set` at `use` sets a secret</must>
</rule>
