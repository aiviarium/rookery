# Services {#services}

Rookery's shared services are facets of the node `rookery`, each with an interface of its own
([interfaces](#topology.interfaces)). Rookery's own parts, its first-party apps, its features,
its plugins and every other app use the same ones, under one access model.

<rule id="app_collections_apart" refs="system.server">
<must>keep each app's collections apart from Rookery's own and from other apps', and let an app reach only its own namespace's through the data service unless a grant says otherwise</must>
</rule>

<rule id="own_parts_as_apps" refs="system.server">
<must>reach the primitives from its own parts through the same storage interfaces the facets serve apps from, never through a backend's types</must>
</rule>
