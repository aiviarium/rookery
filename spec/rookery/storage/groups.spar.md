# Groups {#groups}

Groups hold people, and the access they share. A grant names a group, and every member holds
what it grants. Groups nest: a group in another holds what the outer one is granted. A group
says who may do something, and a [space](#storage.access.space) says where data sits. Neither
stands in for the other.

<term id="group">
A named set of members, kept by the backend: the [principal](#storage.access.principal)
`group:<name>`, with a description, and built in or made by an administrator. Its name is 1 to
63 lower-case letters, digits, `-` and `_`.
</term>

<term id="forwarded_group" aliases={["forwarded group", "forwarded groups"]}>
A group that the identity provider puts a person in and that the hub forwards with their calls,
named with its issuer as `group:<name>@<issuer>`, such as `group:admin@<issuer>`. The backend
reads it from the call and keeps no membership of it.
</term>

<term id="member">
What a [group](#storage.groups.group) holds: a person `user:<sub>`, a guest
`peer:<hub>/user:<sub>`, another group, or a [forwarded group](#storage.groups.forwarded_group).
</term>

<term id="admins">
The built-in group `admins`. Its members are Rookery's own
[administrators](#storage.access.administrators), and the first person who signs in joins it
while it has no member.
</term>

<rule id="members_kept" refs="system.backend">
<must>keep each [group](#storage.groups.group)'s direct [members](#storage.groups.member), refuse as [invalid](#storage.backend.outcomes.invalid) a member that isn't one of their forms, and answer a second add of a member as done</must>
</rule>

<rule id="nesting" refs="system.backend">
<must>let a group be a member of another, and refuse as [invalid](#storage.backend.outcomes.invalid) a member that would put a group inside itself, also when two writes add members at the same time</must>
</rule>

<rule id="inherited_membership" refs="system.backend">
<must>count as members of a group its direct members and, through nesting up to 16 levels, the members of every group in it</must>
<then>a grant to an outer group reaches everyone in the groups below it, and moving a group moves its people's access with it</then>
</rule>

<rule id="principal_set_expanded" refs="system.backend">
<must>make a call's [principal set](#storage.access.principal_set) its acting principal, its [forwarded groups](#storage.groups.forwarded_group), every group that holds the acting principal or one of those groups directly or through nesting, and `*` when the acting principal is a person or a node</must>
<rationale>A provider's groups can be nested in Rookery's, so an organisation's directory decides who is in and Rookery decides what they share.</rationale>
</rule>

<rule id="forwarded_not_kept" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) members for a [forwarded group](#storage.groups.forwarded_group)</must>
<then>a provider's group is managed where it is defined, and Rookery only places it inside its own groups</then>
</rule>

<rule id="disabled_out" refs="system.backend">
<must>leave a disabled person out of every group's members while they stay disabled, and keep their memberships for when they are let in again</must>
</rule>

<rule id="group_deleted" refs="system.backend">
<must>remove a deleted group with its memberships, both its own and those in other groups, and the grants that name it, in one write, and refuse to delete a built-in group as [failed precondition](#storage.backend.outcomes.failed_precondition)</must>
</rule>

<rule id="last_admin" refs="system.backend">
<must>refuse as [failed precondition](#storage.backend.outcomes.failed_precondition) a change that would leave [admins](#storage.groups.admins) with no member who isn't disabled</must>
</rule>

<rule id="groups_signal" refs="system.backend">
<must>signal `access` after every committed change of a group or its members</must>
</rule>

<rule id="groups_are_not_spaces" refs="system.server">
<must>keep people out of the space hierarchy: a team, a department or any other set of people who work together is a group, granted on the spaces they share, never a kind of space</must>
<rationale>Spaces nest data, and groups nest people. One structure can't do both without each tree bending to the other.</rationale>
</rule>

<rule id="rookery_groups_groups_methods" refs="system.server">
<must>offer each `Groups` method of `rookery.groups` as its declaration gives it: `list` at `use` answers the groups; `get` at `use` answers one group with its direct members; `members` at `use` answers everyone in a group, directly or through nesting, with the group each comes through; `of` at `use` answers the groups a principal is in, directly or through nesting; `create` at `manage` makes a group; `delete` at `manage` removes one; `add_member` at `manage` puts a member in a group; `remove_member` at `manage` takes one out</must>
</rule>
