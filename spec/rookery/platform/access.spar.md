# Grants {#access}

Two checks guard every record call: the hub lets the call reach the facet, and the server
checks the record against the caller.

<term id="level">
How much a principal may do with a resource: `view`, `use` or `manage`, each including the
ones before it.
</term>

<term id="grant">
A [level](#platform.access.level) a principal or a group holds on a resource, such as
`use` on a host or `manage` on a service.
</term>

<rule id="record_grants" refs="system.server">
<must>check every call on a record against the grants of the call's acting principal and its groups, on the record and on its parents up to 16 levels</must>
</rule>

<rule id="hub_policy" refs="system.server">
<must>compile the grants on hosts and facets into the hub's policy, and push a change of a grant, an owner or a parent to the hub at once</must>
</rule>

<rule id="method_levels" refs="system.server">
<must>declare on each method the level it needs, `manage` for what acts as root on a host and `use` for what acts as its agent account</must>
</rule>

<rule id="groups_forwarded" refs="system.host_daemon">
<must>give the groups the hub forwards with a call the levels Rookery assigns them, so the local, administrator and operations groups work without a grant per host</must>
</rule>

<rule id="plugin_grants_removed" refs="system.server">
<when>a plugin is uninstalled</when>
<must>remove every grant on its facets</must>
</rule>

<rule id="no_address_identity" refs="system.server">
<must_not>map a network address, a listener or a relay to a principal</must_not>
<then>the network decides only who can reach the edge, and Sparrow decides who is who and who may call what</then>
</rule>

<rule id="access_revoke" refs="system.server">
<must>take a principal's grant on a resource away and end its open streams there when `rookery.access` is asked for `revoke`, which needs `manage` on the resource, and answer not found when the principal held no grant there</must>
</rule>

<rule id="access_filter" refs="system.server">
<must>answer which of the resources a call names, at most 1000, the caller holds at least the level it names on, and answer all of them for an administrator, when `rookery.access` is asked for `filter`, which needs `use`</must>
</rule>

<rule id="access_level_of" refs="system.server">
<must>answer the level another principal holds on a resource, absent when it holds none, when `rookery.access` is asked for `level_of`, which needs `manage` on the resource</must>
</rule>

<rule id="rookery_access_access_methods" refs="system.server">
<must>offer each `Access` method of `rookery.access` as its declaration gives it: `grant` at `use` grants a principal a level on a resource; `grants` at `use` answers who holds what on a resource; `level` at `use` answers the level the caller holds on a resource</must>
</rule>
