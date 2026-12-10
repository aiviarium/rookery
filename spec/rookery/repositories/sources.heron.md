# Sources {#sources}

`rookery.sources` keeps what people do around code, whichever provider holds it: repositories,
change requests, statuses, actions and a timeline. A repository is registered as a provider's
facet and a locator; a folder source is a facet and a path.

<term id="folder_source" aliases={["folder source"]}>
A source that names a folder by the facet that serves its files and an absolute path on it.
</term>

<rule id="folder_by_facet" refs="system.server">
<must>keep a [folder source](#repositories.sources.folder_source) as a facet name that follows Sparrow's grammar and an absolute path, and never call or resolve the facet</must>
<then>the client picks the facet by the interface it implements, and the hub and the facet decide who may read the files</then>
</rule>

<rule id="folder_visibility" refs="system.server">
<must>show a folder source to whoever may view its space</must>
</rule>

<rule id="missing_facet_kept" refs="system.server">
<must>keep a folder source whose facet no longer exists</must>
<then>the client shows it as unreachable, like a source the caller can't reach</then>
</rule>

<rule id="providers_by_clients" refs="system.client">
<must>find the facets of version-control providers and of files itself, by interface hash, rather than asking Rookery for them</must>
</rule>

<rule id="rookery_sources_actions_methods" refs="system.server">
<must>offer each `Actions` method of `rookery.sources` as its declaration gives it: `actions` at `use` answers the actions offered on a target, as far as Rookery can tell: a client still checks abilities against the provider; `declare_action` at `use` offers an action of the caller's namespace; `get` at `use` answers one run of an action, by its id; `invocations` at `use` answers the runs of the caller's actions waiting for an answer, then each new one, until the caller ends the call; `invoke` at `use` runs an action: records the run for its app, which answers with resolve; `remove_action` at `use` takes one of the caller's actions away; `resolve` at `use` answers a run of one of the caller's actions</must>
</rule>

<rule id="rookery_sources_changes_methods" refs="system.server">
<must>offer each `Changes` method of `rookery.sources` as its declaration gives it: `change` at `use` answers one change request; `changes` at `use` answers a repository's change requests, the most recently changed first; `comment` at `use` comments on a change request; `comments` at `use` answers a change request's comments and reviews, oldest first; `create_change` at `use` proposes a change, or updates the one mirrored from the same external place; `review` at `use` reviews a change request; `update_change` at `use` changes a change request: its author, or manage on the repository; an app with use sets state, category and revisions</must>
</rule>

<rule id="rookery_sources_repositories_methods" refs="system.server">
<must>offer each `Repositories` method of `rookery.sources` as its declaration gives it: `register` at `use` registers a repository; `remove_repository` at `use` forgets a repository, with its change requests, statuses and timeline; `repositories` at `use` answers the repositories the caller may view, by name; `repository` at `use` answers one repository; `update_repository` at `use` changes a repository</must>
</rule>

<rule id="rookery_sources_spaces_methods" refs="system.server">
<must>offer each `Spaces` method of `rookery.sources` as its declaration gives it: `add_source` at `use` adds a source to a space; `remove_source` at `use` takes a source out of its space; `sources` at `use` answers a space's sources, in the space's order; `update_source` at `use` relabels or moves a source</must>
</rule>

<rule id="rookery_sources_statuses_methods" refs="system.server">
<must>offer each `Statuses` method of `rookery.sources` as its declaration gives it: `post_status` at `use` sets one of the caller's statuses; `statuses` at `use` answers the statuses on a target, by namespace and name</must>
</rule>

<rule id="rookery_sources_timeline_methods" refs="system.server">
<must>offer each `Timeline` method of `rookery.sources` as its declaration gives it: `append_event` at `use` adds an event of the caller's namespace; `events` at `use` answers a timeline, oldest first; `watch_events` at `use` answers a timeline's events after a seq, then each new one, until the caller ends the call or loses access</must>
</rule>

<rule id="rookery_sources_repository_events" refs="system.server">
<must>send `rookery.sources.changed` on `rookery.events` when a repository is registered or removed, naming the repository and the change, to the people of its space or, when it has none, to its registrar</must>
<then>a client showing a project's sources follows registrations without reading the list again by hand</then>
</rule>
