# Conformance {#conformance}

One suite of checks, derived from this contract, runs against every backend and every blob
store. A backend conforms when it passes all of it; nothing else counts as proof.

<rule id="one_suite" refs={[actors.implementer, storage.any_backend]}>
<must>check every backend with the same suite, and every blob store with the same suite of its own, run with the same checks and the same expected results</must>
</rule>

<rule id="check_per_rule" refs="actors.implementer">
<must>give every rule of this contract whose subject is the backend or the blob store at least one check, named by the rule's path, such as `storage.jobs.claim_once`</must>
<then>a rule without a check shows up as a gap, and a failed check names the rule it holds a backend to</then>
</rule>

<rule id="recorded_filter_cases" refs="actors.implementer">
<must>replay the recorded cases of the filter, each a collection, its rows, filters with the rows each matches, refused filters and orders, against every backend and against the matcher in memory</must>
</rule>

<rule id="concurrent_checks" refs="actors.implementer">
<must>check the rules about writes at the same time with writers in one process that really run at the same time</must>
</rule>

<rule id="restart_checks" refs="actors.implementer">
<must>check what must hold across a restart, such as recovering interrupted jobs, a schema newer than the server and a second process refused, by closing the backend and opening the same database again, or opening it a second time while the first is open</must>
</rule>

<rule id="fresh_backend" refs="actors.implementer">
<must>give each check a backend of its own, migrated and empty, so that checks run in any order and in parallel</must>
</rule>

## Canonical cases {#cases}

<scenario id="stale_revision" refs="storage.collections.writes.revision_check">
<given>a row at revision 3</given>
<when>one write updates it naming revision 3 and commits, and another then updates it naming revision 3</when>
<then>the second is refused as a conflict and the row is at revision 4</then>
</scenario>

<scenario id="racing_upserts" refs="storage.collections.writes.upsert_once">
<given>a collection whose field `slug` is unique and no row with the slug `intro`</given>
<when>ten writers upsert the slug `intro` at the same time</when>
<then>exactly one row has the slug, and nine upserts updated it</then>
</scenario>

<scenario id="failed_batch" refs="storage.collections.writes.batch_all_or_nothing">
<given>a batch of an insert, a job enqueued and an update of a row that doesn't exist</given>
<when>it runs</when>
<then>it fails naming the operation at index 2, and neither the row nor the job exists</then>
</scenario>

<scenario id="feed_in_commit_order" refs="storage.collections.feed.no_late_positions">
<given>two writes that each insert a row and commit in the opposite order of the positions they took</given>
<when>a follower reads the feed while they commit</when>
<then>it never reads the higher position before the lower one</then>
</scenario>

<scenario id="one_claim" refs="storage.jobs.claim_once">
<given>one queued job of the kind `notes.sync`</given>
<when>eight workers claim jobs of that kind at the same time</when>
<then>one worker gets the job at fence 1 and the others get none</then>
</scenario>

<scenario id="lost_claim" refs="storage.jobs.fenced_changes">
<given>a job whose claim at fence 1 ran out and was reclaimed, then claimed again at fence 2</given>
<when>the first worker appends a log line and ends its attempt</when>
<then>both are refused as conflicts, and the job runs on under the second claim</then>
</scenario>

<scenario id="sequence_after_failure" refs="storage.collections.writes.sequence_numbers">
<given>a space whose last issue has the number 7</given>
<when>an insert of an issue fails after taking a number, and another then commits</when>
<then>the committed issue has the number 8</then>
</scenario>

<scenario id="code_point_order" refs="storage.backend.text_by_code_point">
<given>rows whose `title` is `alpha`, `Delta` and `Ägypten`</given>
<when>a query orders them by `title`</when>
<then>they come as `Delta`, `alpha`, `Ägypten`</then>
</scenario>

<rule id="byte_store_suite" refs="actors.implementer">
<must>run one suite of checks against every byte store kind, with the same checks and expected results</must>
<then>a filesystem store and an S3-compatible store are held to the same contract</then>
</rule>
