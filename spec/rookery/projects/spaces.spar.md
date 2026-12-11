# Spaces and projects {#spaces}

Spaces are the data hierarchy: everything people keep sits in one, and a space sits in at most
one parent, whose grants and settings it inherits. Who may reach a space is said by its grants,
to people and to [groups](#storage.groups).

<term id="space">
A place in the data hierarchy, with a kind, an owner and grants on `space://<id>`, the `uri` it states: a person's
own space, a project, or a kind an app declares. Projects and other nested collections are
spaces. A set of people is a [group](#storage.groups.group), never a space.
</term>

<term id="project">
A space of the built-in kind `project`, with a short key that never changes, such as `KITE`.
</term>

<term id="link">
A [resource](#storage.access.resource) a space holds by its address, such as `host://<id>` or `machine://<id>`, with an optional label for what it is there for. A thing may be linked to many spaces. A link says that the thing belongs with the space, and gives nobody a level on it.
</term>

<rule id="nesting" refs="system.server">
<must>let a space have one parent, refuse a parent that would make a cycle, and record the parent so grants and settings inherit through it</must>
</rule>

<rule id="personal_flat" refs="system.server">
<must>refuse children for a person's own space, and refuse it as anyone's parent</must>
</rule>

<rule id="project_keys" refs="system.server">
<must>give keyed spaces a unique, immutable key of 2 to 10 uppercase letters and digits starting with a letter, and keep personal spaces without a key</must>
</rule>

<rule id="membership_is_grants" refs="system.server">
<must>make a space's members its grants, to people or [groups](#storage.groups.group), `view` to read, `use` to take part and `manage` to change members and settings, and show inherited grants with the space they come from</must>
</rule>

<rule id="configuration_as_settings" refs="system.server">
<must>keep a project's configuration as settings at its `space` scope, and only its identity, name, key, parent and archived state, on the space itself</must>
</rule>

<rule id="current_space" refs="system.client">
<must>carry the space it works in with every call it makes for a person, so services and apps resolve settings and access there</must>
</rule>

<rule id="rookery_spaces_spaces_methods" refs="system.server">
<must>offer each `Spaces` method of `rookery.spaces` as its declaration gives it: `create` at `use` makes a space owned by the caller; `get` at `use` answers one space, with the caller's level on it; `kinds` at `use` answers the kinds of space, the built-in `project` and those apps contribute; `link` at `use` links a resource to a space; `links` at `use` answers the links of a space, or of a resource; `list` at `use` answers the spaces the caller may view, their personal space first; `unlink` at `use` takes a link away; `update` at `use` changes a space, or moves it</must>
</rule>

<rule id="link_needs_manage" refs="system.server">
<must>let whoever has `manage` on a space link a resource to it, with a label of at most 100 characters, and take a link away, and refuse with `invalid_argument` an address that is no resource and a longer label, with `not_found` a space the caller may not view and with `permission_denied` one they may not manage</must>
<then>linking a resource that is linked changes its label, and taking away one that is not linked is done</then>
</rule>

<rule id="link_grants_nothing" refs="system.server">
<must>leave the grants, the owner and the parent of a linked resource as they are, neither check that it exists nor ask for a level on it, and have each facet that lists the thing say who may see it</must>
<rationale>a link carries no access, so linking shows a person nothing the thing's own facet would not show them, and the platform cannot tell what a facet's level on a thing includes, such as the level a host's group role gives</rationale>
</rule>

<rule id="links_listed" refs="system.server">
<must>answer the links of a space, only of one scheme when asked, to whoever may view the space, and the links of a resource only in the spaces the caller may view, a page at a time with the cursor of the next, and refuse with `invalid_argument` a query that names neither a space nor a resource</must>
</rule>
