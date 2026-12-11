# People, handles and mentions {#people}

<term id="handle">
A person's unique, lower-case name for mentions, as `@ada`: the provider's login unless they
change it.
</term>

<rule id="profile" refs="system.server">
<must>keep one record per person with a [handle](#people.people.handle), a name, an avatar, pronouns and an email address, and keep preferences such as time zone and locale as their `user` settings</must>
</rule>

<rule id="user_entities" refs="system.server">
<must>register the entity scheme `user://<id>`, indexed by name and handle, so people show in search and resolve as entities</must>
<then>a mention is a link to the person's URI, and a rename breaks none</then>
</rule>

<rule id="ranked_search" refs="system.server">
<must>rank a search for people by handle prefix, then name prefix, then substring, among the people the caller may see: everyone for members of the server, a space's members for its guests</must>
</rule>

<rule id="one_admin_rule" refs="system.server">
<must>count a person as an administrator who is in a group the server's configuration names for administrators, as the hub forwards it, or in [admins](#storage.groups.admins), directly or through nesting, and say which one applies</must>
<then>the hub's grants and Rookery agree, since both read the same groups</then>
</rule>

<rule id="record_before_sign_in" refs="system.server">
<must>let an administrator make the record of a person who has not signed in yet, by their principal, with a name and an email address, and answer an existing record unchanged</must>
<then>someone just invited at their identity provider can be put in groups at once, and their first sign-in finds that record by principal instead of making a second</then>
</rule>

<rule id="who_am_i" refs="system.server">
<must>tell a client who its caller is, their principal, name, handle and avatar, so a shell can show the person instead of guessing</must>
</rule>

<rule id="who_am_i_space" refs="system.server">
<must>name in the answer to `me` the id of the caller's personal space, making that space where the caller has none yet</must>
<then>the space `Spaces.get` finds by that id exists, wherever a client opens it from</then>
</rule>

<rule id="peer_guests" refs="system.server">
<while>a caller reaches the server through a peer hub, as `peer:<hub>/user:<sub>`</while>
<must>treat them as a guest: shown in search and mentions with their hub's name, given no personal settings layers, and granted space access like anyone else</must>
</rule>

<rule id="rookery_users_users_methods" refs="system.server">
<must>offer each `Users` method of `rookery.users` as its declaration gives it: `ensure` at `manage` makes the record of a person who has not signed in yet, such as someone just invited at their identity provider, so they can be put in groups; their first sign-in finds it by principal; `get` at `use` answers one person by their id; `by_principal` at `use` answers one person by their principal, which is what a reference to a person carries, and a guest from another hub by theirs, with what the server knows of them; `list` at `use` answers the people of the installation; `me` at `use` answers the caller, with whether they are an administrator; `search` at `use` answers people whose handle, name or email address match some words: handles first, then names that start with them; `set_disabled` at `manage` lets a person sign in, or stops them and ends their sessions; `update_me` at `use` changes the caller's own name, handle, pronouns or picture</must>
</rule>
