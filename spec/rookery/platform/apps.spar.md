# Apps' declarations {#apps}

An app tells Rookery what it keeps through `rookery.apps`: its collections, its kinds of space and
its settings, in one declaration of the whole set. An app is any hub principal with grants: a
node, such as a plugin's feature service, a key or a person. It reaches its data through the
primitives' facets alone, never the database.

<term id="app">
A namespace of collections, kinds of space and settings, declared as a whole by the principal
that owns it.
</term>

<term id="declaration">
The full set an [app](#platform.apps.app) keeps at one version: its collections with their fields,
its kinds of space and its settings.
</term>

<rule id="own_namespace" refs="system.server">
<must>let a node declare the namespace of its own id with each `.` written `-` (`node:<id>` declares `<id>`, `node:host.0a1b` declares `host-0a1b`), let an administrator declare any namespace, and refuse the namespace `rookery` to everyone</must>
</rule>

<rule id="declare_as_a_whole" refs="system.server">
<must>apply a [declaration](#platform.apps.declaration) in one change: create what is new, change what changed, and leave alone what it no longer lists unless the caller asks to prune</must>
<then>declaring the same thing twice changes nothing</then>
</rule>

<rule id="no_data_lost" refs="system.server">
<must>refuse a declaration that would drop a field or a collection still holding data, with `failed_precondition` naming the collection and the field, and change nothing</must>
</rule>

<rule id="remove_keeps_rows" refs="system.server">
<must>remove an app's declarations on request, and delete its collections' rows only when the caller asks to purge them</must>
</rule>

<rule id="rookery_apps_apps_methods" refs="system.server">
<must>offer each `Apps` method of `rookery.apps` as its declaration gives it: `declare` at `use` applies a declaration: new collections, fields, indexes and settings are added, and a change that would lose data fails with failed_precondition naming it; `get` at `use` answers one app, by namespace; `list` at `use` answers every app that declared itself; `remove` at `manage` removes an app: its collections stop being served and its settings declared</must>
</rule>
