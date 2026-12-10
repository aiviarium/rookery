# Writing rows {#writes}

Inserts, updates, upserts, deletes and restores, one at a time, in a batch or as an import. Each
is a [write](#storage.backend.write): its rows, their history, their changes on the feed and
whatever else it does commit together.

<term id="revision">
A row's `rev`: 1 when it is inserted, and one more with every write that changes it, its moves
to and from the trash included.
</term>

<term id="trash">
Where a deleted row of a collection with `trash` goes: it keeps its values and its `deletedAt`
is set, until it is restored or purged.
</term>

<term id="writer">
Whom a write records as `createdBy` or `updatedBy`: its acting principal.
</term>

<term id="idempotency_key" aliases={["idempotency key"]}>
A key of at most 200 bytes that a caller gives a write so that sending it again does it once,
kept per acting principal for 24 hours.
</term>

<term id="field_op" aliases={["field op", "field ops"]}>
A change to one field that needs no old value from the caller: `increment` a number, `append`
to a list, `removeValue` from a list, `place` an order field, `max` a number or instant, or `unset`.
</term>

## Access {#access}

<rule id="write_levels" refs="system.backend">
<must>require a collection's levels on the row's [resource](#storage.access.resource): its read level, `view` by default, to read a row; its write level, `use` by default, to insert and update; its delete level, the write level by default, to delete and restore; and `manage` to purge</must>
</rule>

<rule id="hidden_is_missing" refs="system.backend">
<must>answer a write to a row the caller may not read as [not found](#storage.backend.outcomes.not_found), and one to a row it may read but lacks the level for as [denied](#storage.backend.outcomes.denied)</must>
</rule>

<rule id="row_resource" refs="system.backend">
<must>check a row of a space-scoped collection against its space, a row of a user-scoped collection as the person's alone, and a row of a global collection against its own `row://<namespace>/<collection>/<id>`, leaving who may insert one to the app whose namespace it is</must>
</rule>

<rule id="own_namespace_only" refs="system.server">
<must>let an app reach only its own namespace's collections, let only administrators and the namespace's app reach a collection marked `admin`, and let only Rookery's own work write the namespace `rookery`</must>
</rule>

## Inserts {#inserts}

<rule id="insert_fills" refs="system.backend">
<must>give an inserted row a new UUIDv7 as its id, revision 1, the same `createdAt` and `updatedAt`, and its [writer](#storage.collections.writes.writer) as `createdBy` and `updatedBy`</must>
</rule>

<rule id="insert_place" refs="system.backend">
<must>put a row of a space-scoped collection in the space the write names, refusing a missing space as [not found](#storage.backend.outcomes.not_found); a row of a user-scoped collection with the acting person, refusing a caller who is no person as [denied](#storage.backend.outcomes.denied); and refuse a space for a collection that isn't space-scoped as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="global_row_owner" refs="system.backend">
<must>make the [writer](#storage.collections.writes.writer) of a new row of a global collection the owner of the row's resource, in the same write</must>
</rule>

<rule id="values_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a value for a field the collection doesn't have, a value its field's type or options don't allow, a missing required field, and a value for a sequence field, and fill an absent field with its default</must>
</rule>

<rule id="sequence_numbers" refs="system.backend">
<must>number each new row's sequence field from 1 per space, person or namespace by the field's scope, one more for each row that commits, never reusing a number, also after a purge</must>
<then>a key such as `LP-12` is unique, and a write that fails takes no number</then>
</rule>

<rule id="sequence_per_group" refs="system.backend">
<must>number a sequence field per the value of the field its declaration names as its [group](#storage.collections.schema.group), one more for each row that commits in that group, never reusing a number, also after a purge, and give rows of one group their numbers in the order they commit</must>
<then>each group counts from 1 on its own, and a failed write takes no number</then>
</rule>

<rule id="log_numbers" refs="system.backend">
<must>give each row of a [log](#storage.collections.schema.log) a `seq` higher than any its collection gave before</must>
</rule>

<rule id="log_appends_only" refs="system.backend">
<must>refuse an update or an upsert of a row of a [log](#storage.collections.schema.log) as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

## Order {#ordering}

<rule id="place_between" refs="system.backend">
<must>place a row of a collection with an order field after, before or between rows of the same [group](#storage.collections.schema.group) under one lock of the group, give it a key between their keys, leave every other row where it is in the order, and refuse a row of another group as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="order_rekey" refs="system.backend">
<when>a key between two neighbours would pass 64 bytes</when>
<may>give the whole group fresh evenly spaced keys in the same write, keeping their order, and place the row among them</may>
<then>keys compare bytewise, and the order of every row of the group is what it was</then>
</rule>

## Updates {#updates}

<rule id="update_changes_given" refs="system.backend">
<must>change only the fields an update gives, by value or by [field op](#storage.collections.writes.field_op), and refuse a field given both ways as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="no_change_no_revision" refs="system.backend">
<must>answer an update that changes no value with the row as it is, recording nothing</must>
</rule>

<rule id="change_bumps_revision" refs="system.backend">
<must>raise a changed row's [revision](#storage.collections.writes.revision) by one, and set its `updatedAt` and `updatedBy`</must>
</rule>

<rule id="revision_check" refs="system.backend">
<while>a write names the revision it expects</while>
<must>refuse it as [conflict](#storage.backend.outcomes.conflict) unless the row is at that [revision](#storage.collections.writes.revision) when the write commits</must>
</rule>

<rule id="watermark_rises" refs="system.backend">
<must>apply the `max` [field op](#storage.collections.writes.field_op) to a number or `datetime` field by keeping the greater of its value and the one the write gives, so it only moves forward whatever order writes commit in</must>
</rule>

<rule id="enum_transitions" refs="system.backend">
<must>hold an enum field with transitions to them: a value that lists no transitions can't change, and a value once set can't be cleared</must>
</rule>

<rule id="trashed_not_updated" refs="system.backend">
<must>answer an update of a row in the [trash](#storage.collections.writes.trash) as [not found](#storage.backend.outcomes.not_found)</must>
</rule>

## Upserts {#upserts}

<rule id="upsert_on_unique" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) an upsert whose fields aren't a unique field or unique set of the collection, or that gives no value for one of them</must>
</rule>

<rule id="upsert_matches" refs="system.backend">
<must>update the row of the same place, outside the trash, whose fields equal the upsert's, with the upsert's other values, and insert a row when there is none</must>
</rule>

<rule id="upsert_once" refs="system.backend">
<must>insert at most one row for concurrent upserts of the same key</must>
</rule>

## Deletes and the trash {#deletes}

<rule id="delete_to_trash" refs="system.backend">
<must>move a deleted row of a collection with a [trash](#storage.collections.writes.trash) there, setting its `deletedAt` and raising its revision, and answer the delete of a row already there with the row unchanged</must>
</rule>

<rule id="delete_for_good" refs="system.backend">
<must>remove for good a deleted row of a collection without a trash, and a purged row, from the trash too</must>
</rule>

<rule id="purge_forgets_access" refs="system.backend">
<must>remove a global row's grants, its owner and the parent links to and from its resource in the write that removes the row</must>
</rule>

<rule id="restore" refs="system.backend">
<must>take a restored row out of the [trash](#storage.collections.writes.trash), clearing its `deletedAt` and raising its revision, and answer the restore of a row outside the trash with the row unchanged</must>
</rule>

## References {#references}

<rule id="references_exist" refs="system.backend">
<must>refuse as [not found](#storage.backend.outcomes.not_found) a write whose reference field names a row that is not in the collection it points at, or is in the trash, checked in the same transaction as the write</must>
</rule>

<rule id="references_follow" refs="system.backend">
<when>a row is removed for good, by a purge or a delete of a collection without a trash</when>
<must>remove the rows that reference it as cascade, clear the field as set null, or, as restrict, refuse the removal as [conflict](#storage.backend.outcomes.conflict), naming how many rows still refer to it, in the same write</must>
</rule>

<rule id="tree_acyclic" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a write of a tree field that makes a row its own ancestor, also when two moves run at the same time</must>
</rule>

<rule id="tree_moves_with" refs="system.backend">
<when>a row's tree field changes</when>
<must>set the field its declaration names as `movesWith` on every row under it to the moved row's value of that field, in the same write</must>
</rule>

## History {#history}

<rule id="history_kept" refs="system.backend">
<while>a collection has history</while>
<must>record each insert, update, delete and restore of a row with its revision, the operation, the [writer](#storage.collections.writes.writer) and, for each field it changed, the value before and after, telling an absent value from null</must>
</rule>

<rule id="history_listed" refs="system.backend">
<must>list a row's history newest first, to a caller who may read the row</must>
</rule>

## Batches and imports {#batches}

<rule id="batch_all_or_nothing" refs="system.backend">
<must>run the 1 to 500 operations of a batch as one [write](#storage.backend.write), answer their results in order, and when one fails, commit none and name the failed operation by its index</must>
</rule>

<rule id="batch_enqueues" refs="system.backend">
<must>let the namespace's app or Rookery's own work enqueue jobs in a batch, each with one attempt, and refuse it to anyone else as [denied](#storage.backend.outcomes.denied)</must>
</rule>

<rule id="import_each_row" refs="system.backend">
<must>insert or upsert each of the up to 500 rows of an import on its own, commit those that succeed together, and report each that failed by its index</must>
</rule>

<rule id="idempotent_writes" refs="system.backend">
<while>a write carries an [idempotency key](#storage.collections.writes.idempotency_key)</while>
<must>answer a repeat of the same request with the rows the first one wrote, as they are now and by their id alone once purged, without writing again, and refuse another request with the same key as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="rookery_data_rows_methods" refs="system.server">
<must>offer each `Rows` method of `rookery.data` as its declaration gives it: `batch` at `use` writes rows and enqueues jobs in one transaction; `delete` at `use` deletes a row: to the trash when the collection has one, for good with purge; `import_op` at `use` imports up to 500 rows in one transaction, reporting the rows that fail by index; `insert` at `use` inserts a row; `restore` at `use` takes a row out of the trash; `update` at `use` changes fields of a row; `upsert` at `use` inserts a row, or updates the one whose on fields match</must>
</rule>
