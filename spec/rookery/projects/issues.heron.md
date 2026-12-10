# Issues {#issues}

Any space with a key, such as a [project](#projects.spaces.project) or a [team](#projects.spaces.team),
holds issues on `rookery.issues`.

<term id="issue">
A tracked piece of work in a keyed space, numbered from 1 by the space's key, such as `KITE-12`,
with a collaborative description document, workflow state, priority, assignees, labels, optional
estimate, due date, cycle, parent and relations.
</term>

<term id="workflow_state" aliases={["workflow state"]}>
One state of a space's ordered workflow, carrying an id, a name, an optional colour and one of five
categories: `backlog`, `unstarted`, `started`, `completed` or `canceled`.
</term>

<term id="cycle">
A numbered time span of a space, with a start date and an exclusive end date, that issues may be
planned for.
</term>

<term id="saved_view" aliases={["saved view"]}>
A named filter, sort order and opaque client display configuration kept for one space, either
personal to its owner or shared with everyone who may view the space.
</term>

| Level on the space | Allows                                                                                 |
| ------------------ | -------------------------------------------------------------------------------------- |
| `view`             | Reading issues, comments, labels, cycles, shared views and history, keeping personal views, and watching |
| `use`              | Creating, editing and moving issues, commenting, and adding or removing relations      |
| `manage`           | Deleting issues, managing labels, cycles and shared views, and deleting anyone's comment |

<rule id="keyed_spaces" refs="system.server">
<must>allow issues only in non-archived spaces that have a key, number them from 1 per space, and never reuse a number after an issue is deleted</must>
<then>personal spaces hold no issues, and an issue's key stays unique for the space's life</then>
</rule>

<rule id="issue_access" refs="system.server">
<must>inherit an issue's grants from its space, let only a comment's writer edit that comment, and delete an issue's comments, relations, activity and description document with the issue</must>
</rule>

<rule id="issue_fields" refs="system.server">
<must>keep each issue's title up to 1024 bytes, a collaborative description document attached to the issue, its workflow state and category, priority (`none`, `urgent`, `high`, `medium` or `low`), up to 20 assignees, up to 50 labels of the same space, optional estimate, optional `YYYY-MM-DD` due date, optional cycle of the same space, optional parent in the same space, and manual rank</must>
</rule>

<rule id="workflow_states" refs="system.server">
<must>resolve a space's ordered [workflow states](#projects.issues.workflow_state) from the space setting `rookery.issues.states`, inheriting from its team or the installation's default, give a new issue the first state when none is named, and treat a state no longer in the workflow as `unstarted`</must>
</rule>

<rule id="lifecycle_timestamps" refs="system.server">
<must>record when an issue first enters a `started` state and keep that timestamp, and record when it enters a `completed` or `canceled` state only for as long as it stays in that category</must>
</rule>

<rule id="sub_issues" refs="system.server">
<must>restrict a sub-issue's parent to another issue in the same space and refuse any parent that would create a cycle</must>
</rule>

<rule id="labels_and_cycles" refs="system.server">
<must>keep label names unique within a space regardless of case and strip a deleted label from its issues, and number each space's [cycles](#projects.issues.cycle) from 1 with an end date after its start date while leaving issues intact when a cycle is deleted</must>
</rule>

<rule id="relations" refs="system.server">
<must>support symmetric and directional relations (`blocks`, `blockedBy`, `related`, `duplicates` and `duplicatedBy`) between two distinct issues when the caller holds `use` on both spaces, and omit any relation pointing to an issue of a space the reader cannot view</must>
<then>neither an issue's key nor its existence leaks across space boundaries</then>
</rule>

<rule id="manual_order" refs="system.server">
<must>place new issues at the top of a space's manual order, let callers move an issue before, after or between other issues of the same space without rewriting siblings, and allow changing its workflow state in the same move</must>
</rule>

<rule id="filtering_and_sorting" refs="system.server">
<must>filter issues across viewable spaces by space, state, category, priority, assignee (including the caller and unassigned), label, cycle, parent and words in the title or key, and sort by manual order, creation time, update time, priority or due date</must>
</rule>

<rule id="saved_views" refs="system.server">
<must>keep each [saved view](#projects.issues.saved_view) scoped to one space, show a personal view only to its owner, show a shared view to everyone who may view the space, and require `manage` on the space to save or delete a shared view</must>
</rule>

<rule id="issue_entities" refs="system.server">
<must>register each issue in the entity index with an alias for its key, such as `issue://KITE-12`, so search finds it and links by key resolve to it, and remove both when the issue is deleted</must>
</rule>

<rule id="issue_comments" refs="system.server">
<must>keep Markdown comments on an issue with threads one level deep, folding a reply to a reply into the top comment's thread, and remove a comment's replies when the comment is deleted</must>
</rule>

<rule id="subscriptions_and_notifications" refs="system.server">
<must>subscribe an issue's creator, assignees, commenters and people mentioned in its comments automatically, let people subscribe or unsubscribe themselves, and send notifications through `rookery.notify` for new assignments, state changes, comments and newly added comment mentions, never notifying someone of their own action or of an issue they cannot view</must>
</rule>

<rule id="issue_history" refs="system.server">
<must>record field changes with values before and after, relation changes and comments in chronological history, oldest first, while leaving manual-order moves out of a reader's history</must>
</rule>

<rule id="live_watch" refs="system.server">
<must>stream matching issues first as a snapshot, then each issue created or changed and the id of each issue deleted or no longer matching without missing any committed change, and restart with a fresh snapshot whenever a grant change alters which spaces the caller may view</must>
</rule>

<rule id="rookery_issues_comments_methods" refs="system.server">
<must>offer each `Comments` method of `rookery.issues` as its declaration gives it: `comment` at `use` writes a comment, and tells those subscribed and those it mentions; `comments` at `use` answers an issue's comments, oldest first; `delete_comment` at `use` deletes a comment and its answers; `edit_comment` at `use` changes a comment's text</must>
</rule>

<rule id="rookery_issues_cycles_methods" refs="system.server">
<must>offer each `Cycles` method of `rookery.issues` as its declaration gives it: `create_cycle` at `use` makes a cycle, numbered in its space; `cycles` at `use` answers a space's cycles, by number; `delete_cycle` at `use` deletes a cycle; its issues keep going without one; `update_cycle` at `use` changes a cycle</must>
</rule>

<rule id="rookery_issues_issues_methods" refs="system.server">
<must>offer each `Issues` method of `rookery.issues` as its declaration gives it: `create` at `use` makes an issue, numbered in its space; `delete` at `use` deletes an issue with its comments, activity and description; `get` at `use` answers one issue; `history` at `use` answers what happened to an issue, oldest first; `list` at `use` answers the issues that match, in an order; `move` at `use` moves an issue in the manual order, and to a state; `relate` at `use` adds a relation between two issues; `states` at `use` answers a space's workflow states, in order, from its settings; `subscribe` at `use` tells the caller of the issue's changes from now on; `unrelate` at `use` takes a relation away; `unsubscribe` at `use` stops telling the caller of the issue's changes; `update` at `use` changes an issue; `watch` at `use` answers the issues that match, then each change to them, until the caller ends the call</must>
</rule>

<rule id="rookery_issues_labels_methods" refs="system.server">
<must>offer each `Labels` method of `rookery.issues` as its declaration gives it: `create_label` at `use` makes a label; `delete_label` at `use` deletes a label and takes it off its issues; `labels` at `use` answers a space's labels, by name; `update_label` at `use` changes a label</must>
</rule>

<rule id="rookery_issues_views_methods" refs="system.server">
<must>offer each `Views` method of `rookery.issues` as its declaration gives it: `delete_view` at `use` deletes a view: its owner, or manage on the space for a shared one; `save_view` at `use` saves a view, new or changed; `views` at `use` answers a space's shared views and the caller's own, by name</must>
</rule>
