# Stored values {#storage_values}

Revisioned values by namespace, which the services build settings and sealed values on.

<rule id="magpie_storage_storage_methods" refs="system.server">
<must>offer each `Storage` method of `magpie.storage` as its declaration gives it: `delete` at `use` removes a value, and answers whether there was one; `get` at `use` answers a stored value and its revision, or nothing; `list` at `use` answers the stored values whose keys start with a prefix; `set` at `use` stores a value and answers its new revision</must>
</rule>
