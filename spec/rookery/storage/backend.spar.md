# The backend {#backend}

What every primitive relies on, whichever database holds its records. Each primitive's own
concern adds the operations it needs on top.

<term id="write">
A call of the contract that changes what the backend holds, such as inserting a row or
claiming a job. Each write is one transaction.
</term>

<term id="signal">
A notice, by a key such as `job:<id>` or `data:<namespace>/<collection>`, that something may
have changed. It carries nothing else: whoever hears it reads the new state itself.
</term>

<term id="namespace">
The app that a collection, a kind of job or a setting belongs to, named by its id: lower-case letters, digits and `-`, starting with a letter, at most
40 characters. Rookery's own records are in the namespace `rookery`.
</term>

<term id="structured_value" aliases={["structured value", "structured values"]}>
A value whose type is known only at run time: null, a boolean, a 64-bit integer, a 64-bit
floating-point number, text, bytes, a time, a UUID, a list of structured values, or a map of
them by name.
</term>

## Transactions and visibility {#transactions}

<rule id="atomic_writes" refs="system.backend">
<must>commit every effect of a [write](#storage.backend.write) together, or none of them</must>
<then>a failed write leaves no part of itself behind, in any primitive it touched</then>
</rule>

<rule id="visible_after_commit" refs="system.backend">
<must>show a [write](#storage.backend.write) to every read that starts after it commits, and to no read before</must>
</rule>

<rule id="own_writes" refs="system.backend">
<must>let a [write](#storage.backend.write) read what it has written so far</must>
</rule>

<rule id="no_lost_updates" refs="system.backend">
<must>run a [write](#storage.backend.write) that changes a record on that record's newest committed state, and keep any other write from changing the record until it commits</must>
<then>two writes to one record never lose each other's change, and a check such as a revision or a claim's fence holds when the write commits</then>
</rule>

<rule id="serial_counters" refs="system.backend">
<must>hand out the numbers of a counter, such as the change feed's positions or a collection's sequence numbers, in the order the writes that take them commit</must>
</rule>

## Signals {#signals}

<rule id="signal_after_commit" refs="system.backend">
<must>send a [signal](#storage.backend.signal) for a change only once the change has committed</must>
</rule>

<rule id="signal_coalesced" refs="system.backend">
<must>coalesce [signals](#storage.backend.signal) per subscriber and key, and never make a writer wait for a subscriber</must>
<then>a slow subscriber gets one notice for many changes, and misses nothing it can't read back</then>
</rule>

<rule id="signal_after_gap" refs="system.backend">
<when>the backend may have missed [signals](#storage.backend.signal), such as when the database's own notices broke off</when>
<must>signal every subscriber of every key once</must>
</rule>

## Values {#values}

<rule id="values_keep_types" refs="system.backend">
<must>read a [structured value](#storage.backend.structured_value) back with the type and the value it was written with, the integer `1` and the number `1.0` apart, and the keys of a map as written</must>
</rule>

<rule id="times_to_the_microsecond" refs="system.backend">
<must>keep every time in UTC to the microsecond, and read it back as it was kept</must>
</rule>

<rule id="text_by_code_point" refs={[system.backend, storage.any_backend]}>
<must>compare and order text by Unicode code point wherever the contract compares or orders it: in filters, orderings, cursors and listings</must>
<rationale>Each database has its own default collation, so an order left to it differs between backends.</rationale>
</rule>

<rule id="no_nul_in_text" refs="system.backend">
<must>refuse text that holds the character NUL as [invalid](#storage.backend.outcomes.invalid)</must>
<rationale>Postgres can't store it in text.</rationale>
</rule>

## Outcomes {#outcomes}

Every operation of the contract ends in its result or in one of these outcomes, with a message
that says what went wrong. The server turns them into Sparrow status codes.

<term id="not_found" aliases={["not found"]}>
What the call names doesn't exist, or the caller may not see that it does.
</term>

<term id="exists">
A create or a rename collides with something that exists.
</term>

<term id="invalid">
The input breaks a rule of the contract, such as a limit or a value of the wrong type.
</term>

<term id="conflict">
A condition the call named no longer holds: a revision or a claim's fence moved on, or existing
records break a new unique index. The caller reads again and decides.
</term>

<term id="failed_precondition" aliases={["failed precondition"]}>
The record isn't in the state the call needs, such as retrying a job that hasn't ended, or a
change to a collection that needs a step first.
</term>

<term id="denied">
The caller may see the record but may not do this with it.
</term>

## Processes {#processes}

<rule id="one_process" refs={[system.backend, storage.any_backend]}>
<must>let one server process at a time use a database, on Postgres as on SQLite, holding a lock on it for as long as the process runs, and refuse a second with a message that names the database</must>
<then>a server that starts again after the first one ended, or lost the database, opens it</then>
<rationale>Claims, the feed's positions, signals and events then need no coordination between processes, so both backends meet the contract the same way.</rationale>
</rule>

<rule id="one_writer" refs="storage.any_backend">
<when>the backend is SQLite</when>
<must>run every [write](#storage.backend.write) on one writer connection, each transaction begun immediately, so writes commit one at a time</must>
<then>no writer waits for another process's lock, and the order writes commit is the order of their writes</then>
<rationale>SQLite has one writer at a time; a pool of writers would turn contention into busy-waiting and lost updates on upgrades.</rationale>
</rule>

<rule id="signals_in_process" refs="storage.any_backend">
<when>the backend is SQLite</when>
<must>deliver [signals](#storage.backend.signal) in process, after the write that sends them commits, and never from a database's own notice channel</must>
<then>the same signal rules hold without `LISTEN`/`NOTIFY`, and a writer never waits for a subscriber</then>
</rule>

<rule id="single_process_lock" refs="storage.any_backend">
<when>the backend is SQLite</when>
<must>hold an exclusive lock on `<database>.lock` for as long as the server process runs, and refuse a second process on the same file with a message that names the database</must>
<then>two servers never share one file, and a server that starts again after the first one ended takes the lock</then>
<rationale>Every backend lets one process use a database; SQLite's lock is the file beside its database, taken before the database opens.</rationale>
</rule>

<rule id="migrations_in_order" refs="system.backend">
<must>apply the migrations of its schema that the database lacks, in order, each in a transaction of its own, before the server uses the database</must>
</rule>

<rule id="newer_schema_refused" refs="system.backend">
<must>refuse to open a database whose schema is newer than the server knows</must>
<then>an older server never writes to a schema it doesn't understand</then>
</rule>
