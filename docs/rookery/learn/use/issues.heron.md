# Projects and issues {#issues}

A project is a space of kind `project`, and a team is a space of kind `team` that holds projects. Both have a key, such as `ROOK`: two to ten capital letters and digits, which never changes. Any space with a key holds issues, numbered from 1 by that key: `ROOK-1`, `ROOK-2`. A number is never given twice, even after an issue is deleted. Personal spaces have no key, so they can't have issues.

Clients call the facet `rookery.issues` on node `rookery`. A plugin's client module calls it through the console's session, as the person signed in.

## Who may do what {#who_may_do_what}

An issue's access is its space's, and a project inherits its team's grants.

| Level on the space | Can |
| --- | --- |
| view | Read issues, comments, labels, cycles, shared views and history, watch issues, and keep personal views |
| use | Make and change issues, move them on a board, comment, and relate issues |
| manage | Delete issues, keep labels, cycles and shared views, and delete anyone's comment |

Only a comment's writer edits it.

## Fields of an issue {#fields_of_an_issue}

| Field | Holds |
| --- | --- |
| `title` | One line, up to 1024 bytes |
| `description` | A document in Magpie's documents, attached to the issue: rich text people edit together |
| `state` | A state of the space's workflow, with its category |
| `priority` | `none`, `urgent`, `high`, `medium` or `low` |
| `assignees` | Up to 20 people |
| `labels` | Labels of the space, up to 50 |
| `estimate` | A number, in the unit the team agrees on |
| `due` | A date, `YYYY-MM-DD` |
| `cycle` | A cycle of the space |
| `parent` | The issue it is a sub-issue of, in the same space |
| `relations` | Other issues, each with a kind: `blocks`, `blockedBy`, `related`, `duplicates` or `duplicatedBy` |
| `rank` | Its place in the space's manual order |

Each issue is also an entity, `issue://<id>`, so it shows up in search. `issue://ROOK-12` resolves to the same entity, so a link by key works in a document or a comment.

## Workflow states {#workflow_states}

The setting `rookery.issues.states` holds a space's states, in order. Set it on a team and its projects use it too, unless one of them sets its own. A new issue takes the first state unless it is given one. The default workflow is the following:

| Id | Name | Category |
| --- | --- | --- |
| `backlog` | Backlog | backlog |
| `todo` | Todo | unstarted |
| `in-progress` | In Progress | started |
| `in-review` | In Review | started |
| `done` | Done | completed |
| `canceled` | Canceled | canceled |

Each state is `{id, name, category, color}`. The category tells Rookery and clients what a state means, whatever it's called. An issue records when it first moved to a started state, and when it moved to a completed or canceled one, for as long as it stays there.

## Boards and lists {#boards_and_lists}

`Issues.list` takes a filter and an order. The filter matches any of these that are given:

- states or their categories
- priorities
- assignees
- labels
- cycles
- a parent issue
- words in the title or the key

The orders:

| Order | Sorts by |
| --- | --- |
| `manual` | The rank, as people arranged the board |
| `created`, `updated` | Newest first |
| `priority` | Urgent first, no priority last |
| `due` | Soonest first, none last |

In a filter, `user:me` stands for the caller and `none` for no assignee. `Issues.move` places an issue after one issue, before another or between two, and can change its state in the same call, as when someone drags a card to another column. New issues go to the top.

`Issues.watch` is for a live board. It sends every issue that matches, then each one that is made or changed, and the id of each that stops matching. When a grant changes what the caller may view, the watch starts over with a fresh list.

Saved views store a filter, an order and how a client shows it, such as a board grouped by state. Its owner alone sees a personal view. Everyone who can view the space sees a shared one, and only those who manage the space may save it.

## Comments and notifications {#comments_and_notifications}

Comments are Markdown. An answer to a comment joins its thread, which is one level deep. A link to a person, `[Ada](user://<id>)`, mentions them.

Those subscribed to an issue are told of its changes:

- who made it
- its assignees
- who commented on it
- who was mentioned in its comments

`Issues.subscribe` and `Issues.unsubscribe` change that for the caller. Rookery sends these notifications through `rookery.notify`, so people can mute each kind:

| Kind | Sent to | When |
| --- | --- | --- |
| `rookery.issues.assigned` | The new assignees | Someone assigns them |
| `rookery.issues.state` | Those subscribed | The issue moves to another state |
| `rookery.issues.comment` | Those subscribed | Someone comments |
| `rookery.issues.mention` | Those mentioned | A comment mentions them |

Nobody is told of what they did themselves, or of an issue they can no longer view. Mentions in the description are the documents' own, `rookery.mention`.

`Issues.history` lists what happened to an issue, oldest first: each change of a field with the value before and after, relations and comments.
