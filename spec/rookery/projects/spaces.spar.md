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
<must>offer each `Spaces` method of `rookery.spaces` as its declaration gives it: `create` at `use` makes a space owned by the caller; `get` at `use` answers one space, with the caller's level on it; `kinds` at `use` answers the kinds of space, the built-in `project` and those apps contribute; `list` at `use` answers the spaces the caller may view, their personal space first; `update` at `use` changes a space, or moves it</must>
</rule>
