# Jobs {#jobs}

Rookery keeps jobs for its own long work and for its features and plugins, in `rookery.jobs`.
A job may name a subject, the resource it acts on, such as `host://<id>`.

<rule id="jobs_seen" refs="system.server">
<must>show a job to the principal that made it, to a caller with `view` on its subject and to administrators, and answer any other caller as if the job didn't exist</must>
</rule>

<rule id="jobs_in_space" refs="system.server">
<must>for a list with a space, answer only jobs whose subject is that space or a resource linked directly to it, with the other filters and the caller's access to each job still in force. Answer as for a missing space if the caller cannot view it. Read the links again with each page</must>
<then>a link gives no access to the jobs of its resource. An empty space never gives the caller's whole queue</then>
</rule>

<rule id="jobs_watched" refs="system.server">
<must>resume a watch with a log after its last sequence, and check the caller's access again on a change of grants and before sending changes or another batch of log lines. End the watch as for a missing job if the caller loses access. A caller that ends a watch leaves the job running</must>
</rule>

<rule id="jobs_controlled" refs="system.server">
<must>let the principal that made a job, a caller with `manage` on its subject and administrators cancel it or retry it, say whether this caller may do so in `can_control` on the job, and record the caller as the maker of the retry</must>
</rule>

<rule id="jobs_enqueued" refs="system.server">
<must>enqueue a job with its kind, its typed parameters, a subject, a time to run it at, an idempotency key and at most 1000 attempts, take the caller as its maker, accept only a kind under the caller's own prefix and a subject on which the caller has `use`, and answer the job's id</must>
</rule>

<rule id="job_steps" refs="system.server">
<must>keep the steps a job's attempt reports, each with an id, a name, a state of pending, running, succeeded, failed or skipped, a one-line summary and its times, numbered in the order they were first reported, replace a step reported again under the same id, start each attempt with no steps, and refuse a report under a stale fence</must>
</rule>

<rule id="job_steps_seen" refs="system.server">
<must>answer a job's steps with the job in `get` and in `watch`, send a step event each time one is set, give each log line the step it names, and leave steps out of `list`</must>
</rule>

<rule id="apply_steps" refs="system.server">
<must>report applying a host as a connect step, a step for the host's own tasks and one step per feature in the order they run, mark a step failed at its first failed task with the task and what it said as its summary, and start the failed job's failure message with that step's name and summary</must>
</rule>

<rule id="rookery_jobs_jobs_methods" refs="system.server">
<must>offer each `Jobs` method of `rookery.jobs` as its declaration gives it: `cancel` at `use` cancels a job: a queued one at once, a running one at its next check; `enqueue` at `use` starts a job of a kind; `get` at `use` answers one job; `list` at `use` answers the jobs the caller may see, newest first; `log` at `use` answers a part of a job's log after a seq; `retry` at `use` runs a failed or cancelled job again with the same parameters, as a new job; `watch` at `use` answers a job's state, then its log and progress as they come, until it ends or the caller ends the call</must>
</rule>

<rule id="rookery_jobs_leases_methods" refs="system.server">
<must>offer each `Leases` method of `rookery.jobs` as its declaration gives it: `acquire` at `use` takes a lease that is free or lapsed, with a new fence; `inspect` at `use` answers who holds a lease, at which fence, until when; `release` at `use` gives up a lease the caller holds; `renew` at `use` extends a lease the caller holds at its fence</must>
</rule>
