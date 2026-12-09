# Grants {#access}

Two checks guard every record call: the hub lets the call reach the facet, and the server
checks the record against the caller.

<term id="level">
How much a principal may do with a resource: `view`, `use` or `manage`, each including the
ones before it.
</term>

<term id="grant">
A [level](#services.access.level) a principal or a group holds on a resource, such as
`use` on a space or `manage` on a document.
</term>

<rule id="record_grants" refs="system.server">
<must>check every call on a record against the grants of the call's acting principal and its groups, on the record and on its parents up to 16 levels</must>
<then>a grant on a space covers what is in it</then>
</rule>

<rule id="method_levels" refs="system.server">
<must>declare on each method the level it needs</must>
</rule>

<rule id="groups_forwarded" refs="system.server">
<must>give the groups the hub forwards with a call the levels the server's configuration assigns them, so administrators and members need no grant per record</must>
</rule>

<rule id="no_address_identity" refs="system.server">
<must_not>map a network address to a principal</must_not>
<then>Sparrow decides who is who and who may call what</then>
</rule>

<rule id="magpie_access_access_methods" refs="system.server">
<must>offer each `Access` method of `magpie.access` as its declaration gives it: `filter` at `use` answers those of some resources the caller holds a level on, in one call; `grant` at `use` grants a principal a level on a resource; `grants` at `use` answers who holds what on a resource; `level` at `use` answers the level the caller holds on a resource; `level_of` at `use` answers the level another principal holds on a resource; `revoke` at `use` takes a principal's grant on a resource away, and ends its open streams there</must>
</rule>
