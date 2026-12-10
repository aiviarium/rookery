# Stored values {#storage_values}

Revisioned values by namespace, which the services build settings and sealed values on.

<rule id="structured_storage" refs="system.server">
<must>store values as structured Sparrow values, integers, floats, times, bytes, UUIDs, lists and maps, never as JSON text, so a value reads back with the types it was written with</must>
</rule>

<rule id="set_many_together" refs="system.backend">
<must>store several values in one transaction when asked, each under its own revision condition, storing none of them when one fails</must>
</rule>

<rule id="rookery_storage_storage_methods" refs="system.server">
<must>offer each `Storage` method of `rookery.storage` as its declaration gives it: `delete` at `use` removes a value, and answers whether there was one; `get` at `use` answers a stored value and its revision, or nothing; `list` at `use` answers the stored values whose keys start with a prefix; `set` at `use` stores a value and answers its new revision</must>
</rule>
