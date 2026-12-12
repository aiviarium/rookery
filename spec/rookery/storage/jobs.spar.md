# Jobs {#jobs}

Work that runs later or takes long: queued, claimed by a worker for a lease that its heartbeats
renew, logged, and ended with a result or a failure. A claim carries a fence, so a worker whose
claim was taken over can no longer change the job.

<term id="job">
A record of work: its UUIDv7 id, kind, subject, parameters, state, attempts, result or failure,
progress, log, who created it and when, when it may run, started and finished, and the job it
belongs to, if any.
</term>

<term id="kind">
What a job does, as dotted names of letters, digits, `-` and `_`, at most 200 bytes, such as
`notes.sync`.
</term>

<term id="claim">
A worker's hold on a running job: the job's fence at the time, and when the hold runs out unless
it is renewed.
</term>

<term id="fence">
A number of a job that goes up by one each time a worker claims it.
</term>

| State       | Means                                    | Next                                       |
| ----------- | ---------------------------------------- | ------------------------------------------ |
| `queued`    | waits until it may run and is claimed    | `running`, `cancelled`, `failed`           |
| `running`   | a worker holds a claim on it             | `succeeded`, `failed`, `cancelled`, `queued` |
| `succeeded` | ended with a result                      | none                                       |
| `failed`    | ended with a failure                     | none                                       |
| `cancelled` | ended because someone cancelled it       | none                                       |

## Enqueueing and reading {#enqueue}

<rule id="enqueue_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a job whose [kind](#storage.jobs.kind) isn't one, whose subject isn't a [resource](#storage.access.resource) URI, or that asks for fewer than 1 or more than 100 attempts</must>
</rule>

<rule id="enqueue_queued" refs="system.backend">
<must>keep an enqueued [job](#storage.jobs.job) queued with its parameters as [structured values](#storage.backend.structured_value), to run once the time it names has come or at once</must>
</rule>

<rule id="enqueue_idempotent" refs="system.backend">
<must>answer an enqueue whose kind and idempotency key a job has with that job, whatever its state, and enqueue nothing</must>
<then>an enqueue sent again after its answer was lost runs once</then>
</rule>

<rule id="jobs_listed" refs="system.backend">
<must>list jobs newest first, by kinds, subject, states, creator and the job they belong to, 50 at a time unless asked otherwise and at most 500. When given a set of subjects as well, restrict the list to that set before paging. An empty set matches no job</must>
</rule>

<rule id="log_read" refs="system.backend">
<must>answer a job's log lines after a number, in order, at most 1000 at a time</must>
</rule>

## Claims {#claims}

<rule id="claim_oldest_ready" refs="system.backend">
<must>claim for a worker the queued job of the kinds it asks for whose time to run came first, then the lowest id, setting it running, raising its attempt and its [fence](#storage.jobs.fence) by one, recording when it first started, and holding the [claim](#storage.jobs.claim) for the lease asked</must>
</rule>

<rule id="claim_once" refs="system.backend">
<must>give a queued job to at most one worker, also when several workers claim at the same time</must>
</rule>

<rule id="fenced_changes" refs="system.backend">
<must>accept a heartbeat, log lines, progress and the end of an attempt only from the holder of the job's current [claim](#storage.jobs.claim), while the job runs, and answer any other as [conflict](#storage.backend.outcomes.conflict)</must>
<then>a worker whose claim ran out and was taken over can't change the job any more</then>
</rule>

<rule id="heartbeat_renews" refs="system.backend">
<must>renew a [claim](#storage.jobs.claim) for the lease asked on each heartbeat, and answer whether someone asked to cancel the job</must>
</rule>

<rule id="log_numbered" refs="system.backend">
<must>number a job's log lines from 1, one more for each line across all its attempts, and keep each with its time, its attempt, its level, `debug`, `info`, `warn` or `error`, its text and its fields</must>
</rule>

<rule id="steps_kept" refs="system.backend">
<must>keep the steps a [claim](#storage.jobs.claim)'s holder reports for the attempt, each by its id with its name, its state, `pending`, `running`, `succeeded`, `failed` or `skipped`, a summary and its times, numbered from 1 in the order first reported, a step with an id already reported replacing that one in place, a log line keeping the step it names, and the next attempt starting with none</must>
</rule>

## Ending attempts {#ending}

<rule id="finish_attempt" refs="system.backend">
<must>end an attempt as `succeeded` with its result; as `queued` again after the wait the worker asks for when it failed, attempts are left and the worker asks for a retry; and else as `failed` with its failure</must>
</rule>

<rule id="cancel_wins" refs="system.backend">
<must>end an attempt of a job someone asked to cancel as `cancelled`, without a result or a failure, whatever the worker reports</must>
</rule>

<rule id="cancel" refs="system.backend">
<must>cancel a queued job at once, mark a running job as asked to cancel, and answer a job that has ended as it is</must>
</rule>

<rule id="retry_ended" refs="system.backend">
<must>retry only a failed or cancelled job, as a new job with its kind, subject, parameters, attempts and the job it belongs to, and refuse others as [failed precondition](#storage.backend.outcomes.failed_precondition)</must>
</rule>

<rule id="recover_interrupted" refs="system.backend">
<must>end, when the server starts working jobs of some kinds, every attempt of those kinds that another worker left running: as `failed`, interrupted, for a kind that runs once or a job without attempts left, else as `queued` again at once</must>
</rule>

<rule id="reclaim_lapsed" refs="system.backend">
<must>end in the same way every running attempt whose [claim](#storage.jobs.claim) ran out, except those the asking worker still runs</must>
</rule>

<rule id="fail_queued_by_prefix" refs="system.backend">
<must>end every queued job whose kind starts with a prefix as `failed` with a given failure, and answer how many</must>
</rule>

## Waking workers {#waking}

<rule id="job_signal" refs="system.backend">
<must>signal `job:<id>` after every committed change of a job: its state, its log or its progress</must>
</rule>

<rule id="queued_signal" refs="system.backend">
<must>signal `jobs` after a write that queues a job, or queues one again, commits</must>
</rule>

<rule id="next_ready" refs="system.backend">
<must>answer when the next queued job of some kinds may run</must>
</rule>

<rule id="rookery_jobs_jobs_methods" refs="system.server">
<must>offer each `Jobs` method of `rookery.jobs` as its declaration gives it: `cancel` at `use` cancels a job: a queued one at once, a running one at its next check; `enqueue` at `use` starts a job of a kind; `get` at `use` answers one job; `list` at `use` answers the jobs the caller may see, newest first; `log` at `use` answers a part of a job's log after a seq; `retry` at `use` runs a failed or cancelled job again with the same parameters, as a new job; `watch` at `use` answers a job's state, then its log and progress as they come, until it ends or the caller ends the call</must>
</rule>

<rule id="rookery_jobs_leases_methods" refs="system.server">
<must>offer each `Leases` method of `rookery.jobs` as its declaration gives it: `acquire` at `use` takes a lease that is free or lapsed, with a new fence; `inspect` at `use` answers who holds a lease, at which fence, until when; `release` at `use` gives up a lease the caller holds; `renew` at `use` extends a lease the caller holds at its fence</must>
</rule>
