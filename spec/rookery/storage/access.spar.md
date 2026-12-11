# Grants on resources {#access}

Rows, entities and spaces are resources that principals hold levels on. The server asks the
backend for a caller's level before it lets a call read or change one, and a query of rows
asks for the rows the caller may read.

<term id="resource">
Something grants are held on, named by a URI `scheme://id` of at most 500 bytes, whose scheme is
lower-case letters, digits, `-` and `.`: a space `space://<id>`, one global row `row://<namespace>/<collection>/<id>`, or an entity.
</term>

<term id="principal">
Who a grant is for: a person `user:<sub>`, a group `group:<name>`, a node `node:<id>`, a program acting for itself `key:<fingerprint>`, a plugin acting on its own `plugin:<id>`, a guest from a peer hub `peer:<hub>/user:<sub>`, or `*` for
everyone signed in. A plugin's id is at most 40 lower-case letters, digits and `-`, starts with a letter, and isn't `rookery`.
</term>

<term id="principal_set" aliases={["principal set"]}>
The principals a call acts as: its acting principal, its groups, both the ones the hub forwards
and Rookery's own that hold it, and `*` when the acting principal is a person or a node, as
[groups](#storage.groups.principal_set_expanded) gives them.
</term>

<term id="level">
How much a principal may do with a resource: `view`, `use` or `manage`, each including the ones
before it.
</term>

<term id="parent">
The resource another is in, such as the space a row's entity sits in: a resource inherits the
grants and the owner of its parent, its parent's parent, and so on.
</term>

<term id="space">
A place that rows and entities sit in, the resource `space://<id>`, inside at most one parent
space whose grants it inherits.
</term>

<term id="administrators">
The callers whose [principal set](#storage.access.principal_set) holds the group `group:admin`,
as the hub forwards it, or the built-in group [admins](#storage.groups.admins), and Rookery's own
work.
</term>

<rule id="grant_replaces" refs="system.backend">
<must>keep at most one grant per [principal](#storage.access.principal) and [resource](#storage.access.resource), a new grant replacing the old one with its level, author and time</must>
</rule>

<rule id="grant_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a grant whose resource isn't a [resource](#storage.access.resource) URI, whose principal isn't one of the forms of a [principal](#storage.access.principal), or whose level isn't `view`, `use` or `manage`</must>
</rule>

<rule id="revoke_missing" refs="system.backend">
<must>answer a revoke of a grant that isn't there as [not found](#storage.backend.outcomes.not_found)</must>
</rule>

<rule id="level_of_set" refs="system.backend">
<must>answer as a [principal set](#storage.access.principal_set)'s [level](#storage.access.level) on a resource `manage` when its acting principal owns the resource or a resource it is in, and otherwise the highest level granted to any principal of the set on the resource or a resource it is in, or none</must>
</rule>

<rule id="sixteen_levels_up" refs="system.backend">
<must>follow a resource's [parents](#storage.access.parent) up to 16 levels when it computes a level, and ignore any further up</must>
</rule>

<rule id="administrators_manage" refs="system.backend">
<must>give the [administrators](#storage.access.administrators) `manage` on every resource</must>
</rule>

<rule id="one_owner" refs="system.backend">
<must>keep at most one owner per resource, setting an owner replacing the one before and an empty owner clearing it</must>
</rule>

<rule id="one_parent" refs="system.backend">
<must>keep at most one [parent](#storage.access.parent) per resource, setting a parent replacing the one before and an empty parent taking the resource out</must>
</rule>

<rule id="no_cycles" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a parent that would put a resource inside itself, also when two writes set parents at the same time</must>
</rule>

<rule id="forget_resource" refs="system.backend">
<must>remove a forgotten resource's grants, owner and parent together</must>
</rule>

<rule id="filter_in_order" refs="system.backend">
<must>answer which of up to 1000 resources a principal set holds at least a level on, in the order they were asked, and refuse more as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="grants_listed" refs="system.backend">
<must>list a resource's owner, its own grants, and the grants it inherits, the inherited nearest first, then by level from the highest, then by principal</must>
</rule>

<rule id="access_signal" refs="system.backend">
<must>signal `access` after every committed change of a grant, an owner or a parent</must>
<then>a live query notices when what its caller may read has changed</then>
</rule>

<rule id="space_parent" refs="system.backend">
<must>make a [space](#storage.access.space)'s creator its owner and its parent space its [parent](#storage.access.parent) as a resource, in the write that creates or moves the space</must>
<then>a space never exists, even for a moment, without the owner and the grants it inherits</then>
</rule>

<rule id="spaces_kept" refs="system.backend">
<must>keep every [space](#storage.access.space) once it is made, archived or not</must>
<then>rows in a space never lose the space they belong to</then>
</rule>

<term id="link">
A [space](#storage.access.space)'s reference to a [resource](#storage.access.resource) that belongs with it, such as `host://<id>`, with an optional label for what it is there for, and who made it and when.
</term>

<rule id="space_links" refs="system.backend">
<must>keep at most one [link](#storage.access.link) for each space and resource, so that linking again changes the label only, and taking away a link that is not there is done</must>
</rule>

<rule id="links_paged" refs="system.backend">
<must>answer the links of a space by resource, or those of a resource by space, only of one scheme when asked, a page at a time in code point order, each page after the position the one before ended at</must>
<then>a client that follows the pages sees every link that did not change meanwhile once</then>
</rule>

<rule id="links_forgotten" refs="system.backend">
<must>drop every link to a resource, in every space, when told the resource is gone</must>
</rule>
