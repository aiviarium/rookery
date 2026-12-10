# Entities {#entities}

The index of everything with a URI that apps and Rookery register, so that others can find,
reference and search it: a row of an entity collection, a document, an issue.

<term id="entity">
A thing in the index, named by a URI `scheme://id` of at most 2048 characters whose scheme is
lower-case letters, digits, `.` and `-`, starting with a letter: with a title, a subtitle, an
icon, the [space](#storage.access.space) or the parent entity it sits in, whether it is private,
its owner, its references and its text.
</term>

<term id="alias">
A URI that resolves to another entity, such as an issue's old key after it moved.
</term>

<term id="reference">
A link from a source URI, in a named field or none, to a target URI: what the source mentions or
points at.
</term>

<rule id="register_replaces" refs="system.backend">
<must>register an entity anew or replace what it had, its owner, place and references included, and keep its first 64 KiB of text for search</must>
</rule>

<rule id="register_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) an entity whose URI, parent or a reference isn't `scheme://id`, that is its own parent, or that has more than 1000 references</must>
</rule>

<rule id="own_schemes" refs="system.backend">
<must>let a [namespace](#storage.backend.namespace) register entities and aliases only of the schemes it declares, its own name or its name followed by a dot and more, and refuse others as [denied](#storage.backend.outcomes.denied)</must>
</rule>

<rule id="one_namespace_per_entity" refs="system.backend">
<must>refuse as [denied](#storage.backend.outcomes.denied) a namespace that registers or removes an entity another namespace registered</must>
</rule>

<rule id="entity_access" refs="system.backend">
<must>make an entity's owner the owner of its [resource](#storage.access.resource), and its parent entity, or else its space, its [parent](#storage.access.parent), unless it is private, in the write that registers it</must>
<then>whoever may view the place an entity sits in may view the entity, and nobody sees an entity before its grants apply</then>
</rule>

<rule id="remove_entity" refs="system.backend">
<must>remove an entity together with its grants, owner and parent and the references it makes, keep the references and aliases to it, which then dangle, and answer whether there was one</must>
</rule>

<rule id="alias_needs_target" refs="system.backend">
<must>refuse as [not found](#storage.backend.outcomes.not_found) an alias to an entity that doesn't exist, refuse an alias to itself as [invalid](#storage.backend.outcomes.invalid), and let an alias set again replace its target</must>
</rule>

<rule id="references_replaced" refs="system.backend">
<must>replace the references of a source in one field as a whole, also for a source that isn't registered, such as a row's reference fields</must>
</rule>

<rule id="visible_entities" refs="system.backend">
<must>show an entity to the namespace that registered it, to the [administrators](#storage.access.administrators), and to callers whose level on it is at least `view`, and to nobody else</must>
</rule>

<rule id="resolve" refs="system.backend">
<must>resolve up to 100 URIs, following aliases, to the entities the caller may view, in the order asked and each once, and refuse more as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="search_words" refs={[system.backend, storage.any_backend]}>
<must>match an entity search against the [words](#storage.collections.reads.search.word) of an entity's title, subtitle and text, each of up to 16 words of the search as the start of a word, all of them</must>
</rule>

<rule id="search_rank" refs="system.backend">
<must>order an entity search's matches so that an entity matched in its title comes before one matched only in its subtitle, and that before one matched only in its text, then by when it was last registered, the newest first, then by URI, and order a search without words by that time alone</must>
</rule>

<rule id="search_counts" refs="system.backend">
<must>answer with each page of a search, at most 100 and 20 by default, how many of the first 1000 matches the caller may view are of each scheme, over every scheme</must>
</rule>

<rule id="references_listed" refs="system.backend">
<must>list what an entity the caller may view refers to, or what refers to it or to one of its aliases, in the order the references were made, with the entity at the other end when the caller may view it and marked dangling when it doesn't exist</must>
</rule>

<rule id="rookery_entities_entities_methods" refs="system.server">
<must>offer each `Entities` method of `rookery.entities` as its declaration gives it: `alias` at `use` makes a URI of the caller's scheme resolve to another entity; `references` at `use` answers what an entity refers to, or what refers to it, across apps, as far as the caller may view; `register` at `use` registers or updates an entity of a scheme the caller declares; `remove` at `use` removes an entity of the caller's scheme; `resolve` at `use` answers the entities of some URIs that the caller may view, aliases followed; `search` at `use` answers entities the caller may view that match words, best first, with counts by scheme; `text` at `use` answers the text of entities the caller may read, to read, search or give a model</must>
</rule>
