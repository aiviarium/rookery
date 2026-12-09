# Repositories and change requests {#sources}

Rookery keeps a list of repositories and the change requests on them. It doesn't store code. The code lives with a provider, and every provider speaks the same interface, `rookery.vcs@1`. Git is one provider. A provider for another system, with server-side commits and file locks, speaks the same interface and declares what it can do.

Clients call the facet `rookery.sources` on node `rookery`. A plugin's client module calls it through the console's session, as the person signed in.

## Repositories {#repositories}

Each repository records its name, which provider serves it, and where the provider finds it, such as a path on a host. The provider and locator together are unique, so the same repository can't be registered twice.

A repository registered in a space takes the space's grants, and a project inherits its team's. One registered without a space belongs to whoever registered it.

| Level | Can |
| --- | --- |
| view | Read the repository, its change requests, statuses, actions and timeline |
| use | Register repositories in the space, open and review change requests, comment, post statuses and events, and run actions |
| manage | Change and remove the repository, and change anyone's change request |

A plugin acting on its own gets only what it was granted. To let a build or queue plugin post statuses in a project, grant `plugin:<id>` use on the project, like a person.

Each repository is an entity, `repository://<id>`, and each change request is one too, `change://<id>`, so both show up in search.

## A project's sources {#a_projects_sources}

A space, such as a project, keeps a list of what it works from. `Spaces.sources` answers it in the order people set, and `Spaces.updateSource` moves an entry or renames it.

| Kind | What it is | The caller needs |
| --- | --- | --- |
| `repository` | A registered repository | View on the repository |
| `folder` | A host and an absolute path on it | Use on the host |
| `document` | Any entity's URI, such as a document or a plugin's page | View on the entity |

Registering a repository in a space adds it to the list. Removing the repository, or its host for a folder, takes the entry away too.

Anyone with view on the space reads the list. Use on the space adds, moves and removes entries. Reaching an entry takes the level in the table above.

| The caller | Sees of an entry |
| --- | --- |
| Can reach it | Its title, its reference and its label |
| Can't reach it | Its kind and its label. `visible` is false |

A label is optional. Whoever gives one chooses what everyone who views the space reads. Without a label, an entry's name is its own title, shown only to people who can reach it.

A folder's entry gives the host's node, `host.<id>`. A client reads and writes the folder through that host's file methods.

## Providers {#providers}

A provider is a facet with the interface `rookery.vcs@1`. One facet serves many repositories, told apart by the locator. Clients call the provider directly, at the facet name the repository records.

Revisions and branches are opaque strings. Each has a label to show people, such as a short hash or a changelist number. Clients don't parse either.

A provider declares its abilities in `Repository.info`. A method that needs an ability the provider lacks fails with `FailedPrecondition`.

| Ability | Means |
| --- | --- |
| `workingCopy` | Has a checkout with local changes |
| `staging` | Changes are staged before a commit |
| `localCommits` | A commit is kept in the checkout until it's pushed |
| `serverCommits` | A commit goes straight to the server |
| `locks` | Files can be locked |
| `sparse` | A checkout can leave paths out |
| `stacks` | Commits can be stacked on each other for review |
| `rewrite` | History can be rewritten, as with an amend |
| `branches` | Has branches |
| `merge` | Can merge one branch into another |
| `tags` | Has tags |
| `worktrees` | Can keep linked working copies at other paths, such as git worktrees |

Diffs are unified, one per file, and mark binary files and renames. The status of a checkout is a list of changed paths, which a provider may sort into groups such as staged and unstaged, or changelists.

## Git checkouts on hosts {#git_checkouts_on_hosts}

Every host serves its git checkouts as the provider `host.<id>.vcs`. A repository's locator is the absolute path of a checkout's top folder on the host, such as `/home/agent/game`. To register one:

```json
{"name": "Game", "provider": "host.<id>.vcs", "locator": "/home/agent/game", "space": "<project id>"}
```

| `host.<id>.vcs` | |
| --- | --- |
| Who can call it | Anyone with use on the host, for reading too. View on the host isn't enough |
| Where | Checkouts inside the agent's file roots: its home, and the folders the host's file browser shows |
| As whom | Git runs as the agent account, with that account's configuration and keys |
| Groups of changes | `staged` and `unstaged` |
| Abilities | Every one but `serverCommits`, `locks` and `stacks` |

A revision's id is its full commit hash, and its label is the short hash. A commit counts as a draft until a remote branch contains it.

| Method | In git |
| --- | --- |
| `merge` onto the checkout's branch | Runs in the checkout. Its files follow the branch |
| `merge` onto another branch | Leaves the checkout alone |
| `merge` with a conflict | Aborts. The branch stays where it was |
| `push` | Sends the branch to its remote, else `origin`. A refusal is `Unavailable` |
| `addWorktree` | Adds a git worktree inside the agent's file roots. Its path works as a repository locator |
| `removeWorktree` | Removes a linked git worktree. Uncommitted changes need `force` |

When the agent account has no name or email address for git, commits name `Rookery <rookery@localhost>`.

## Change requests {#change_requests}

A change request proposes merging a source branch into a target branch. Each one has a number, counted per repository from 1. A number is never given twice.

| Field | Holds |
| --- | --- |
| `state` | Any word the workflow uses, such as `open`, `queued` or `merged` |
| `category` | `open`, `merged` or `closed`, whatever the state is called |
| `draft` | Whether it's ready for review |
| `reviewers` | The people asked, and each one's verdict |
| `approvals` | How many reviewers approved |
| `external` | The system and id of a change request this one mirrors |
| `mergedRevision` | The revision it was merged as |

A review gives a verdict: `approved`, `changesRequested` or `commented`. Reviewers who are asked get a notification.

A plugin that mirrors another system's change requests passes `external` to `Changes.createChange`. Calling it again with the same system and id updates the mirror instead of making another.

The author, or someone with manage, can change anything. A plugin with use can move a change request along: its state, category and revisions. It can't rewrite the title, description or reviewers.

## Statuses, actions and events {#statuses_actions_and_events}

Plugins add to change requests, branches, revisions and repositories without Rookery knowing what they do. Each plugin writes in its own namespace, its id.

| Kind | What it is |
| --- | --- |
| Status | A named state on a target, such as a build that is `running` or a check that is `failure`. Posting the same name again replaces it |
| Action | A button a plugin offers on targets, with a form described as data |
| Event | An entry on a target's timeline |

An action says which targets it applies to: kinds, repositories, categories of change requests, and abilities the provider needs. Its form is a list of fields, each a text, number, choice, person, branch or revision.

When someone runs an action, Rookery checks the input against the form and records an invocation. The plugin hears it on `Actions.invocations`. When it has finished, it answers with `Actions.resolve`.

Rookery records its own events on the timeline, such as a change request opened, reviewed or updated, and a status that changed. Their kinds start with `rookery.`, which plugins can't use. `Timeline.watchEvents` sends the timeline from a point, then each new event.

## Workflows are plugins {#workflows_are_plugins}

Merge queues, required checks and review rules belong to plugins, built from statuses, actions and events. A merge queue might work like this:

1. Declares an action `enqueue` on open change requests, with a priority field.
2. Hears each run on `Actions.invocations`.
3. Posts a status `queue` with the position, and an event when the change request enters the queue.
4. Merges through the provider, then sets the change request's category to `merged` with the merged revision.
5. Resolves the run.
