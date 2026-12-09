# rookery.vcs@1 {#rookery_vcs_v1}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

A version control provider: a repository's branches, tags, revisions, diffs, trees and files, and, as the provider's abilities allow, its working copy, staging, commits, pushes, branches, merges, rewriting, stacks, locks, sparse workspaces and linked working copies. Revisions and branches are opaque ids.

- Version: 1.1.0
- Implemented by: a provider's facet, such as host.&lt;id>.vcs, published by rookeryd for the git checkouts on a host, or by a plugin
- Hash: `01ab5d2e57e2c929aaa8d6f0f8e6197a2a0e7b825006bc2bbaa0d7e810e7ab3a53`
- Vectors: vectors/rookery.vcs@1.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Repository {#rookery_vcs_v1_service_0_repository}

Reading a repository.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `info` | [Repo](#rookery_vcs_v1_repo) | [RepoInfo](#rookery_vcs_v1_repoinfo) | use | not_found | What a repository is and what the provider can do with it. (idempotent) |
| 1 | `branches` | [Repo](#rookery_vcs_v1_repo) | list&lt;[Branch](#rookery_vcs_v1_branch)> | use | not_found | Its branches. (idempotent) |
| 2 | `tags` | [Repo](#rookery_vcs_v1_repo) | list&lt;[Tag](#rookery_vcs_v1_tag)> | use | not_found, failed_precondition | Its tags. Needs tags. (idempotent) |
| 3 | `log` | [LogQuery](#rookery_vcs_v1_logquery) | [LogPage](#rookery_vcs_v1_logpage) | use | invalid_argument, not_found | Revisions, newest first. (idempotent) |
| 4 | `revision` | [RevisionRef](#rookery_vcs_v1_revisionref) | [Revision](#rookery_vcs_v1_revision) | use | not_found | One revision, with the paths it changed. (idempotent) |
| 5 | `diff` | [DiffQuery](#rookery_vcs_v1_diffquery) | list&lt;[FileDiff](#rookery_vcs_v1_filediff)> | use | invalid_argument, not_found | How files differ between two revisions, or a revision and the working copy. (idempotent) |
| 6 | `tree` | [TreeQuery](#rookery_vcs_v1_treequery) | list&lt;[TreeEntry](#rookery_vcs_v1_treeentry)> | use | not_found | A folder's entries, folders first. (idempotent) |
| 7 | `read` | [ReadFile](#rookery_vcs_v1_readfile) | [FileContent](#rookery_vcs_v1_filecontent) | use | invalid_argument, not_found | Part of a file's content. (idempotent) |

## Service 1: WorkingCopy {#rookery_vcs_v1_service_1_workingcopy}

Changing a repository, as its abilities allow.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 20 | `status` | [Repo](#rookery_vcs_v1_repo) | [WorkingState](#rookery_vcs_v1_workingstate) | use | not_found, failed_precondition | The working copy's changes. Needs workingCopy. (idempotent) |
| 21 | `stage` | [Paths](#rookery_vcs_v1_paths) | [WorkingState](#rookery_vcs_v1_workingstate) | use | invalid_argument, not_found, failed_precondition | Stages paths. Needs staging. (idempotent) |
| 22 | `unstage` | [Paths](#rookery_vcs_v1_paths) | [WorkingState](#rookery_vcs_v1_workingstate) | use | invalid_argument, not_found, failed_precondition | Unstages paths. Needs staging. (idempotent) |
| 23 | `commit` | [Commit](#rookery_vcs_v1_commit) | [Revision](#rookery_vcs_v1_revision) | use | invalid_argument, not_found, failed_precondition | Makes a revision of the changes. Needs localCommits or serverCommits. |
| 24 | `push` | [Push](#rookery_vcs_v1_push) | unit | use | not_found, failed_precondition, unavailable | Sends local commits to where the branch goes. Needs localCommits. |
| 25 | `switchBranch` | [BranchRef](#rookery_vcs_v1_branchref) | [WorkingState](#rookery_vcs_v1_workingstate) | use | not_found, failed_precondition | Switches the working copy to a branch. Needs workingCopy. |
| 26 | `createBranch` | [NewBranch](#rookery_vcs_v1_newbranch) | [Branch](#rookery_vcs_v1_branch) | use | invalid_argument, not_found, already_exists, failed_precondition | Makes a branch. Needs branches. |
| 27 | `deleteBranch` | [BranchRef](#rookery_vcs_v1_branchref) | unit | use | failed_precondition | Deletes a branch. Needs branches. (idempotent) |
| 28 | `merge` | [Merge](#rookery_vcs_v1_merge) | [Revision](#rookery_vcs_v1_revision) | use | invalid_argument, not_found, failed_precondition, aborted | Merges onto a branch and answers its new head. Needs merge. |
| 29 | `amend` | [Commit](#rookery_vcs_v1_commit) | [Revision](#rookery_vcs_v1_revision) | use | invalid_argument, not_found, failed_precondition | Replaces the current revision with one of these changes and this message. Needs rewrite. |
| 30 | `stack` | [Repo](#rookery_vcs_v1_repo) | list&lt;[Revision](#rookery_vcs_v1_revision)> | use | not_found, failed_precondition | The current stack of draft changes, the bottom first. Needs stacks. (idempotent) |
| 31 | `locks` | [Repo](#rookery_vcs_v1_repo) | list&lt;[Lock](#rookery_vcs_v1_lock)> | use | not_found, failed_precondition | The files locked. Needs locks. (idempotent) |
| 32 | `lock` | [Paths](#rookery_vcs_v1_paths) | list&lt;[Lock](#rookery_vcs_v1_lock)> | use | invalid_argument, not_found, failed_precondition, aborted | Locks files for the caller. Needs locks. |
| 33 | `unlock` | [Paths](#rookery_vcs_v1_paths) | unit | use | invalid_argument, failed_precondition | Unlocks files the caller holds. Needs locks. (idempotent) |
| 34 | `setSparse` | [Sparse](#rookery_vcs_v1_sparse) | [RepoInfo](#rookery_vcs_v1_repoinfo) | use | invalid_argument, not_found, failed_precondition | Sets the paths a workspace holds. Needs sparse. |
| 35 | `worktrees` | [Repo](#rookery_vcs_v1_repo) | list&lt;[Worktree](#rookery_vcs_v1_worktree)> | use | not_found, failed_precondition | The repository's working copies, the main one first. Needs worktrees. (idempotent) |
| 36 | `addWorktree` | [NewWorktree](#rookery_vcs_v1_newworktree) | [Worktree](#rookery_vcs_v1_worktree) | use | invalid_argument, not_found, already_exists, permission_denied, failed_precondition | Adds a linked working copy at a path, usable as a repository of its own. Needs worktrees. |
| 37 | `removeWorktree` | [RemoveWorktree](#rookery_vcs_v1_removeworktree) | unit | use | invalid_argument, not_found, permission_denied, failed_precondition | Removes a linked working copy. Refused when it has uncommitted changes unless force is set. Needs worktrees. |

## Types {#rookery_vcs_v1_types}

### Principal {#rookery_vcs_v1_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Cursor {#rookery_vcs_v1_cursor}

alias 66. An opaque position in a list or a stream. Pass it back as it is.

Encoded as bytes.

### Ability {#rookery_vcs_v1_ability}

enum 128. Something a provider can do beyond reading.

| Sigil | Value | |
|---|---|---|
| 128 | `workingCopy` | A repository is a checkout or workspace with local changes: status, switch. |
| 129 | `staging` | Changes are staged before a commit: stage, unstage. |
| 130 | `localCommits` | Commits stay in the working copy until they are pushed: commit, push. |
| 131 | `serverCommits` | A commit goes straight to the server: commit, with no push. |
| 132 | `locks` | Files are locked for one person at a time: lock, unlock, locks. |
| 133 | `sparse` | A workspace holds only some paths: setSparse. |
| 134 | `stacks` | Changes stack on each other as drafts: stack. |
| 135 | `rewrite` | History can be rewritten: amend. |
| 136 | `branches` | Branches are made and deleted here: createBranch, deleteBranch. |
| 137 | `merge` | One branch is merged onto another here: merge. |
| 138 | `tags` | Revisions have tags: tags. |
| 151 | `worktrees` | A repository can have linked working copies at other paths: worktrees, addWorktree, removeWorktree. |

### Repo {#rookery_vcs_v1_repo}

struct 129. A repository of the provider.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The provider's locator of it, as rookery.sources holds it. |

### RepoInfo {#rookery_vcs_v1_repoinfo}

struct 130. What a repository is.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `label` | string | Its name for people. |
| 1 | `defaultBranch` | string, optional | The branch work goes onto. |
| 2 | `current` | string, optional | The branch the working copy is on. |
| 3 | `abilities` | list&lt;[Ability](#rookery_vcs_v1_ability)> | What the provider can do with it. |
| 4 | `sparse` | list&lt;string> | The paths a sparse workspace holds. Empty: all of them. |
| 5 | `webUrl` | string, optional | Where people see it on the web. |

### Signature {#rookery_vcs_v1_signature}

struct 131. Who wrote a revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Their name, as the revision holds it. |
| 1 | `email` | string, optional | Their address, as the revision holds it. |
| 2 | `principal` | [Principal](#rookery_vcs_v1_principal), optional | The person in Rookery, when the provider knows them. |

### ChangeKind {#rookery_vcs_v1_changekind}

enum 132. How a path changed.

| Sigil | Value | |
|---|---|---|
| 139 | `added` | It is new. |
| 140 | `modified` | Its content changed. |
| 141 | `deleted` | It is gone. |
| 142 | `renamed` | It moved, from from. |
| 143 | `copied` | It was copied, from from. |
| 144 | `typeChanged` | It became another kind of entry, such as a link. |
| 145 | `conflicted` | A merge left it in conflict. |
| 146 | `untracked` | It is in the working copy and not under version control. |

### PathChange {#rookery_vcs_v1_pathchange}

struct 133. A path that changed.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | The path, with / between parts. |
| 1 | `kind` | [ChangeKind](#rookery_vcs_v1_changekind) | How it changed. |
| 2 | `from` | string, optional | Where it came from, when renamed or copied. |
| 3 | `group` | string, optional | The working copy's group it is in, such as staged, when the provider groups changes. |
| 4 | `binary` | bool | Whether its content is binary. |

### Branch {#rookery_vcs_v1_branch}

struct 134. A named, movable reference to a revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name, which callers pass back. |
| 1 | `label` | string | Its name for people. |
| 2 | `head` | string | The revision it points at. |
| 3 | `upstream` | string, optional | The branch it follows elsewhere. |
| 4 | `ahead` | uint, optional | Revisions it has that its upstream lacks. |
| 5 | `behind` | uint, optional | Revisions its upstream has that it lacks. |
| 6 | `current` | bool | Whether the working copy is on it. |

### Tag {#rookery_vcs_v1_tag}

struct 135. A named, fixed reference to a revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `name` | string | Its name. |
| 1 | `revision` | string | The revision. |
| 2 | `message` | string, optional | What it says, when annotated. |

### Revision {#rookery_vcs_v1_revision}

struct 136. A revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id, opaque: callers pass it back and never parse it. |
| 1 | `label` | string | A short name for people, such as an abbreviated hash or a number. |
| 2 | `parents` | list&lt;string> | The revisions it follows, the first first. |
| 3 | `author` | [Signature](#rookery_vcs_v1_signature) | Who wrote it. |
| 4 | `at` | timestamp | When it was made. |
| 5 | `message` | string | What it says. |
| 6 | `changes` | list&lt;[PathChange](#rookery_vcs_v1_pathchange)>, optional | The paths it changed, when asked for one revision. |
| 7 | `draft` | bool | Whether it is a draft not yet shared, such as an unpushed commit or a stacked change. |

### LogQuery {#rookery_vcs_v1_logquery}

struct 137. Revisions, newest first.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `from` | string, optional | Back from this revision or branch. Absent: the current branch, else the default. |
| 2 | `path` | string, optional | Only revisions that changed this path. |
| 3 | `limit` | uint, optional | At most this many items. The callee may give fewer, and caps it. |
| 4 | `after` | [Cursor](#rookery_vcs_v1_cursor), optional | Go on after this position, from next of the previous page. |

### LogPage {#rookery_vcs_v1_logpage}

struct 138. A page of revisions.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revisions` | list&lt;[Revision](#rookery_vcs_v1_revision)> | Newest first. |
| 1 | `next` | [Cursor](#rookery_vcs_v1_cursor), optional | Where the next page starts. Absent on the last page. |

### RevisionRef {#rookery_vcs_v1_revisionref}

struct 139. One revision.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `revision` | string | A revision or a branch. |

### DiffQuery {#rookery_vcs_v1_diffquery}

struct 140. The differences between two states.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `from` | string, optional | The old revision or branch. Absent with to: to's first parent. |
| 2 | `to` | string, optional | The new revision or branch. Absent: the working copy. |
| 3 | `paths` | list&lt;string> | Only these paths, or below them. Empty: all. |
| 4 | `group` | string, optional | Of the working copy, only this group, such as staged. |
| 5 | `maxBytes` | uint, optional | At most this much patch text in all; files past it come without their patch. |

### FileDiff {#rookery_vcs_v1_filediff}

struct 141. How one file differs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | The path. |
| 1 | `kind` | [ChangeKind](#rookery_vcs_v1_changekind) | How it changed. |
| 2 | `from` | string, optional | Where it came from, when renamed or copied. |
| 3 | `binary` | bool | Whether it is binary. A binary file never has a patch. |
| 4 | `patch` | string, optional | The unified diff of its text, with three lines of context. |
| 5 | `truncated` | bool | Whether its patch was left out or cut for size. |

### TreeQuery {#rookery_vcs_v1_treequery}

struct 142. The entries of a folder.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `revision` | string, optional | At this revision or branch. Absent: the working copy, else the default branch. |
| 2 | `path` | string, optional | The folder. Absent: the root. |

### EntryKind {#rookery_vcs_v1_entrykind}

enum 143. What an entry of a tree is.

| Sigil | Value | |
|---|---|---|
| 147 | `file` | A file. |
| 148 | `folder` | A folder. |
| 149 | `link` | A symbolic link. |
| 150 | `other` | Something else, such as a nested repository. |

### TreeEntry {#rookery_vcs_v1_treeentry}

struct 144. An entry of a folder.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its path from the root. |
| 1 | `name` | string | Its name. |
| 2 | `kind` | [EntryKind](#rookery_vcs_v1_entrykind) | What it is. |
| 3 | `size` | uint, optional | A file's size in bytes. |
| 4 | `locked` | string, optional | Who holds a lock on it, when the provider has locks. |

### ReadFile {#rookery_vcs_v1_readfile}

struct 145. A file's content.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `revision` | string, optional | At this revision or branch. Absent: the working copy, else the default branch. |
| 2 | `path` | string | The file. |
| 3 | `offset` | uint, optional | From this byte. |
| 4 | `limit` | uint, optional | At most this many bytes (default and most 1 MiB). |

### FileContent {#rookery_vcs_v1_filecontent}

struct 146. Part of a file.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | The file. |
| 1 | `size` | uint | Its whole size in bytes. |
| 2 | `data` | bytes | The bytes read. |
| 3 | `binary` | bool | Whether it looks binary. |
| 4 | `truncated` | bool | Whether there is more after data. |

### WorkingState {#rookery_vcs_v1_workingstate}

struct 147. A working copy's changes.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `branch` | string, optional | The branch it is on. |
| 1 | `head` | string, optional | The revision it is at. |
| 2 | `changes` | list&lt;[PathChange](#rookery_vcs_v1_pathchange)> | Its changed paths. With groups, a path can be in more than one. |
| 3 | `groups` | list&lt;string> | The provider's groups of changes, in order, such as staged and unstaged. Empty: none. |

### Paths {#rookery_vcs_v1_paths}

struct 148. Paths of a repository.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `paths` | list&lt;string> | The paths. Empty: every changed path, for stage and unstage. |

### Commit {#rookery_vcs_v1_commit}

struct 149. A commit to make.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `message` | string | What it says. |
| 2 | `paths` | list&lt;string> | Only these paths. Empty: what is staged, or with no staging area every change. |
| 3 | `principal` | [Principal](#rookery_vcs_v1_principal), optional | Who it is for, when the provider maps people to authors. |

### Push {#rookery_vcs_v1_push}

struct 150. Sending local commits.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `branch` | string, optional | This branch. Absent: the current one. |

### NewBranch {#rookery_vcs_v1_newbranch}

struct 151. A branch to make.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `name` | string | Its name. |
| 2 | `from` | string, optional | At this revision or branch. Absent: the current revision. |
| 3 | `switch` | bool | Switch the working copy to it. |

### BranchRef {#rookery_vcs_v1_branchref}

struct 152. One branch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `branch` | string | The branch. |

### Merge {#rookery_vcs_v1_merge}

struct 153. Merging one branch or revision onto a branch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `source` | string | The branch or revision to merge. |
| 2 | `target` | string | The branch it goes onto. |
| 3 | `message` | string, optional | The message of the revision a merge makes. |

### Lock {#rookery_vcs_v1_lock}

struct 154. A file locked for one person.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | The file. |
| 1 | `holder` | string | Who holds it, as the provider names them. |
| 2 | `principal` | [Principal](#rookery_vcs_v1_principal), optional | The person in Rookery, when the provider knows them. |
| 3 | `since` | timestamp | Since when. |

### Sparse {#rookery_vcs_v1_sparse}

struct 155. The paths a workspace holds.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `paths` | list&lt;string> | The paths. Empty: all of them. |

### Worktree {#rookery_vcs_v1_worktree}

struct 156. A working copy of a repository, such as a git worktree.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | string | Its locator, such as a path on the host. |
| 1 | `branch` | string, optional | The branch it is on. |
| 2 | `head` | string, optional | The revision it is at. |
| 3 | `main` | bool | Whether this is the repository's main working copy. |

### NewWorktree {#rookery_vcs_v1_newworktree}

struct 157. A linked working copy to add.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `path` | string | Its locator, such as a path on the host. |
| 2 | `branch` | string | The branch to check out, or the new branch to make when create is set. |
| 3 | `create` | bool | Make a new branch instead of checking out an existing one. |
| 4 | `from` | string, optional | Start the new branch at this revision or branch. Absent: the current revision. |

### RemoveWorktree {#rookery_vcs_v1_removeworktree}

struct 158. A linked working copy to remove.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `repo` | string | The repository. |
| 1 | `path` | string | The linked working copy's locator. |
| 2 | `force` | bool | Remove it even when it has uncommitted changes. |
