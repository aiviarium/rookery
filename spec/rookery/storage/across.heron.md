# Writes across primitives {#across}

Some writes change records of more than one primitive. Each is still one
[write](#storage.backend.write), whichever backend holds them, so no primitive ever sees the
others half done. Besides the writes below, the concerns of each primitive name theirs: an
entity with its grants ([entities](#storage.entities)), a space with its owner and parent
([grants on resources](#storage.access)), a global row with its owner and, when it goes, its
grants ([deletes](#storage.collections.writes.deletes)), and a blob's bytes before its record
([blobs](#storage.blobs)).

<rule id="one_transaction_for_all" refs={[system.backend, storage.any_backend]}>
<must>let a write of any primitive enqueue jobs, set grants, owners and parents, register entities and their references, and write rows, in its own transaction</must>
<rationale>An app's write and the work it starts must commit together on either backend, without a queue or a lock of a database of its own.</rationale>
</rule>

<rule id="row_write_bundle" refs="system.backend">
<must>commit a row write together with its change on the feed, its history, the numbers it took and its idempotency record</must>
</rule>

<rule id="row_enqueues_job" refs="system.backend">
<must>make a job that a batch enqueues exist only once the batch commits, claimable from then on like any other job, and signal it queued after the commit</must>
<then>a row and the job that acts on it appear together, or neither does</then>
</rule>

<rule id="signals_and_events_follow" refs="system.server">
<must>send the signals and events of a write that spans primitives only once all of it has committed</must>
</rule>
