# Storage and secrets {#secrets}

Magpie keeps its own values in the same storage and secrets services it offers everyone.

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
<must>refuse every caller, administrators included, access to the secrets of namespace `magpie` through `magpie.secrets`</must>
<then>Magpie's own secrets never leave the server</then>
</rule>

<rule id="secrets_never_returned" refs="system.server">
<must_not>return a secret value from any read except to the app that declared it</must_not>
</rule>

<rule id="structured_storage" refs="system.server">
<must>store values as structured Sparrow values, integers, floats, times, bytes, UUIDs, lists and maps, never as JSON text, so a value reads back with the types it was written with</must>
</rule>

<rule id="magpie_secrets_secrets_methods" refs="system.server">
<must>offer each `Secrets` method of `magpie.secrets` as its declaration gives it: `delete` at `use` removes a secret; `get` at `use` answers a secret's value: a global one for its namespace's owner or an administrator, a person's for that person; `list` at `use` answers the secrets the caller may see, without their values; `rename` at `use` gives a secret another name; `set` at `use` sets a secret</must>
</rule>
