# Repositories {#repositories}

The interface `rookery.vcs` reads and changes repositories. A provider implements it: each
host's daemon does for the Git checkouts on that host, as the facet `host.<id>.vcs`, and a
plugin may do it for another system. A repository is named by its locator; for Git it is the
absolute path of a working copy's top folder.

<rule id="provider_abilities" refs="system.host_daemon">
<must>list, in the answer about a repository, the abilities its provider has beyond reading, from working copy, staging, local commits, server commits, locks, sparse workspaces, stacks, rewriting history, branches, merges, tags and linked working copies, and refuse a call that needs an ability the provider lacks</must>
<then>a client offers what the system holds and draws no Git concept onto one that lacks it</then>
</rule>

<rule id="reading" refs="system.host_daemon">
<must>answer a repository's default branch, branches, tags, log, a revision, a diff between revisions, the index or the working copy, a folder of a revision and a file of it, and page a log with a cursor so that a branch that moves doesn't shift the pages</must>
</rule>

<rule id="diff_bounded" refs="system.host_daemon">
<must>bound the patch text of one diff at the size the caller asks for, or at the provider's default when it asks for none, and mark binary files rather than send their bytes as text</must>
</rule>

<rule id="drafts_marked" refs="system.host_daemon">
<must>mark as a draft each commit or change that no remote holds yet, such as an unpushed commit</must>
</rule>

<rule id="changing" refs="system.host_daemon">
<must>report a working copy's status, stage and unstage paths, commit the staged changes or only the paths a call names, push, switch, create and delete branches, merge one branch onto another, amend, lock and unlock files and set a sparse workspace's paths, each as its abilities allow</must>
</rule>

<rule id="merge_off_the_working_copy" refs="system.host_daemon">
<must>merge onto a branch that the working copy is not on without touching the working copy's files</must>
</rule>

<rule id="linked_working_copies" refs="system.host_daemon">
<must>list, add and remove linked working copies, each usable as a repository of its own, and refuse to remove one with uncommitted changes unless the call forces it</must>
</rule>

<rule id="host_repositories" refs="system.host_daemon">
<must>serve on a host only the working copies inside the [agent account](#hosts.hosts.agent_account)'s file roots, run its version control as that account, at `use` on the host, and refuse a locator, or a linked working copy's path, that is relative or outside those roots</must>
</rule>

<rule id="arguments_not_options" refs="system.host_daemon">
<must_not>let a revision, a branch name or a path a caller sends reach the version control command as an option</must_not>
<instead>pass revisions as resolved ids, check branch names, and pass paths as literal paths after the end of the options</instead>
</rule>

<rule id="no_prompts" refs="system.host_daemon">
<must>run version control without credential prompts, so that a call fails rather than hangs, and give a commit the daemon's own identity when the account has none</must>
</rule>

<rule id="credentials_stay" refs="system.host_daemon">
<must_not>return the credentials in a remote's URL</must_not>
<instead>answer a remote's web address without them</instead>
</rule>

<rule id="rookery_vcs_repository_methods" refs="system.host_daemon">
<must>offer each `Repository` method of `rookery.vcs` as its declaration gives it: `info` at `use` lists what a repository is, with its default and current branches and its sparse paths; `branches` at `use` lists the branches with what each follows, how far ahead or behind it is, and which one the working copy is on; `tags` at `use` lists the tags with the revision each names and an annotated tag's message; `log` at `use` answers revisions newest first, only those that changed a path, at most 50 by default or 200 asked for, with a cursor as `reading` says and draft marks as `drafts_marked` says; `revision` at `use` answers one revision and the paths it changed since its first parent, marked a draft as `drafts_marked` says; `diff` at `use` lists how files differ between two revisions, or a revision and the working copy or its index, by the paths and the group asked for, with each patch bounded as `diff_bounded` says, and refuses a group beside `to`, `from` beside unstaged changes and a group it doesn't know; `tree` at `use` lists a folder's entries, folders first, at a revision or in the working copy, and answers not found for a folder a revision hasn't got; `read` at `use` answers part of a file at a revision or in the working copy, at most 1 MiB unless less is asked, and says whether it looks binary or was cut short; `files` at `use` lists every file's path, sorted, at a revision or in the working copy with untracked files and without ignored ones, at most 20000 by default or 100000 asked for, and says whether it stopped there; `search` at `use` finds the lines of the working copy's text files that hold a text, literally or as a POSIX extended regular expression, ignoring case unless asked, below the paths asked for, at most 50 per file and 500 in all by default or 5000 asked for, each with its path, line, column and at most 1000 bytes of the line, and refuses an empty text and a regular expression it can't read; `checkpoint`, `restoreCheckpoint`, `checkpoints` and `deleteCheckpoints` at `use` do what their rules below say</must>
</rule>

<rule id="checkpoint" refs="system.host_daemon">
<must>make a named checkpoint of a working copy: a commit of its tracked changes and untracked files, without ignored files, under a ref in `refs/checkpoints/`, leaving the branch, the index and HEAD as they were; refuse a name that isn't at most 200 characters of parts of letters, digits, dots, underscores and dashes without `..`, and overwrite a checkpoint of the same name</must>
</rule>

<rule id="restore_checkpoint" refs="system.host_daemon">
<must>put a working copy's files back as they were in a named checkpoint, removing files added since it and emptying folders left behind, without moving HEAD, changing branches or touching the index, and answer not found when the checkpoint isn't there</must>
</rule>

<rule id="checkpoint_list" refs="system.host_daemon">
<must>list the checkpoints below a prefix, newest first, with each name, commit and time, and refuse a prefix that isn't a valid checkpoint name</must>
</rule>

<rule id="delete_checkpoints" refs="system.host_daemon">
<must>delete every checkpoint below a prefix and answer how many were deleted, refusing a prefix that isn't a valid checkpoint name so that no call deletes every checkpoint by accident</must>
</rule>

<rule id="rookery_vcs_working_copy_methods" refs="system.host_daemon">
<must>offer each `WorkingCopy` method of `rookery.vcs` as its declaration gives it: `status` at `use` answers the branch and revision the working copy is at and every changed path, untracked and conflicted ones included, each in its staged or unstaged group; `stage` at `use` stages the paths, every changed path when none are named, and answers the new state; `unstage` at `use` unstages the paths, every path when none are named, taking them out of the index when there is no commit yet, and answers the new state; `commit` at `use` makes a revision of the staged changes or only the paths named, staging a named path's new changes too, and refuses an empty message and nothing staged, as `changing` says; `push` at `use` pushes a branch, the current one unless named, to the remote it follows or origin, and refuses a branch that isn't there or has no remote; `switch_branch` at `use` switches the working copy to a branch, local or one a remote has, and answers the new state; `create_branch` at `use` makes a branch at a revision it names or the current one, switching to it when asked, and refuses a name that is taken and a repository with no commit; `delete_branch` at `use` deletes a branch, a branch not there being no error, and refuses the branch the working copy is on; `merge` at `use` merges a source onto a target branch and answers its new head, aborting one that conflicts, and leaving the working copy alone as `merge_off_the_working_copy` says when the target is another branch; `amend` at `use` replaces the current revision with the same changes and a new message, refusing an empty message and a repository with no commit to amend; `stack` at `use` fails with a failed precondition, since Git keeps no stacks; `locks` at `use` fails with a failed precondition, since Git keeps no locks; `lock` at `use` fails with a failed precondition, since Git keeps no locks; `unlock` at `use` fails with a failed precondition, since Git keeps no locks; `set_sparse` at `use` sets the paths a sparse workspace holds, all of them when none are named, and answers the repository's new description; `worktrees` at `use` lists the working copies, the main one first, each with its branch and revision; `add_worktree` at `use` adds a linked working copy at an absolute path on the host, checking out a branch or making a new one from a revision, and refuses a path in use, a branch already there and `from` without `create`; `remove_worktree` at `use` removes a linked working copy, forcing past uncommitted changes when asked as `linked_working_copies` says, and refuses the main working copy and one that isn't there</must>
</rule>
