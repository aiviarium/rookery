# Declaring collections {#schema}

A namespace declares its collections, and declares them again, grown, when it changes. The
backend keeps each collection's rows in whatever layout it likes, as long as the rows read back
as declared.

<term id="collection">
A named set of rows of one [namespace](#storage.backend.namespace), with its fields, its scope,
its kind and its options: a name of letters, digits and `_`, starting with a letter, at most 48
characters.
</term>

<term id="scope">
Whom a collection's rows belong to: each row to one [space](#storage.access.space) (`space`, the
default), to one person (`user`), or to the namespace as a whole (`global`).
</term>

<term id="log">
A collection of kind `log`: rows that are only appended, numbered in order, and dropped once
they are older than the collection's retention.
</term>

<term id="group">
The rows of one collection that share a value of one field, such as the messages of one
conversation: what a sequence field numbers and an order field sorts within.
</term>

<term id="system_fields" aliases={["system fields"]}>
The fields every row has besides its declared ones: `id`, `spaceId` or `userId` by its scope,
`createdAt` and `createdBy`, and, in a collection that isn't a [log](#storage.collections.schema.log),
`updatedAt`, `updatedBy`, `rev` and `deletedAt`; a log's rows have `seq` instead.
</term>

| Type       | A value is                                                         | Filter and order               |
| ---------- | ------------------------------------------------------------------ | ------------------------------ |
| `text`, `longtext`, `path` | text                                               | by code point                  |
| `enum`     | one of the declared values                                         | by code point                  |
| `richtext` | a document, as a map                                               | equality only                  |
| `json`     | any [structured value](#storage.backend.structured_value)          | equality only                  |
| `integer`  | a 64-bit integer                                                   | numerically                    |
| `number`   | a finite 64-bit floating-point number                              | numerically                    |
| `boolean`  | `true` or `false`                                                  | equality only                  |
| `date`     | a day, `YYYY-MM-DD`                                                | as a date                      |
| `datetime` | an instant, kept in UTC to the microsecond                         | as an instant                  |
| `ref`      | an entity URI, `scheme://id`                                       | as the URI                     |
| `refs`     | a list of entity URIs, each once                                   | `contains` only                |
| `sequence` | a number the backend gives, per its scope or the group it names    | numerically                    |
| `order`    | a key that sorts between two others, compared bytewise, at most 64 bytes, unique in its group (a field, or `space` for the row's space), the collection when it names none | by bytes |
| `bytes`    | bytes, at most `maxBytes`, 1 MiB by default                        | null or not                    |
| `blob`     | a blob's id                                                        | as text                        |
| `vector`   | a list of as many numbers as its dimensions, 1 to 16000            | null or not                    |

<rule id="declaration_checked" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a declaration with a collection declared twice, more than 200 fields, a field named as a [system field](#storage.collections.schema.system_fields), `and`, `or` or `not`, or starting with `_`, a field name that isn't letters, digits and `_` starting with a letter within 63 characters, an index or unique set that names no field, or a reference field that names a collection of another app</must>
</rule>

<rule id="field_options" refs="system.backend">
<must>hold each field to the options its declaration gives: `required`, `default`, `min` and `max` for numbers, `minLength` and `maxLength` in characters and `pattern` for text, the values of an `enum`, `maxBytes` for bytes, the dimensions of a vector, `to`, the scheme a `ref` or `refs` field points at, `group` for a `sequence` or `order` field, `collection` and `onDelete` for a `ref`, and `tree`, with `movesWith`, the field a subtree move sets, for a `ref` to its own collection</must>
</rule>

<rule id="search_on_text" refs="system.backend">
<must>accept `search` only on fields of type `text`, `longtext`, `richtext`, `enum` and `path`</must>
</rule>

<rule id="log_limits" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a [log](#storage.collections.schema.log) with history, a trash, an entity or a sequence field, and retention or partitions on a collection that isn't a log, and a retention shorter than a day</must>
</rule>

<rule id="unique_per_place" refs="system.backend">
<must>hold a unique field, or a unique set of fields, among the rows of one space, or of one person, or of the namespace by the collection's scope, that aren't in the trash</must>
</rule>

<rule id="case_insensitive_unique" refs={[system.backend, storage.any_backend]}>
<must>compare the values of a unique field marked `caseInsensitive` after Unicode simple case folding</must>
<rationale>Each database lower-cases text by rules of its own, and SQLite's built-in only folds ASCII.</rationale>
</rule>

<rule id="schemes_unique" refs="system.backend">
<must>refuse as [exists](#storage.backend.outcomes.exists) an entity collection whose scheme another namespace's collection has, and as [invalid](#storage.backend.outcomes.invalid) one whose scheme is `space`, `user`, `group`, `row`, `job`, `doc`, `blob`, `node` or `rookery`</must>
</rule>

<rule id="definition_grows" refs="system.backend">
<must>apply a namespace's declaration again by adding what is new, collections, fields, indexes, unique sets, enum values and search on a field, and change nothing when it equals the one kept</must>
<then>declaring the same collections twice is safe, and a newer declaration that only grows needs no step</then>
</rule>

<rule id="other_changes_need_steps" refs="system.backend">
<must>refuse as [failed precondition](#storage.backend.outcomes.failed_precondition), applying nothing, a declaration that removes a collection or a field, changes a field's type, a collection's scope, kind or entity scheme, turns its trash off, removes enum values, changes a vector's dimensions, a reference's scheme or collection, a sequence's scope or group, or adds a sequence field, and name every such difference</must>
</rule>

<rule id="unique_against_rows" refs="system.backend">
<must>refuse as [conflict](#storage.backend.outcomes.conflict), applying nothing, a new unique index or set that rows already kept break</must>
</rule>

<rule id="steps" refs="system.backend">
<must>make each step of a namespace's migration, renaming or dropping a field, renaming or dropping a collection, or emptying its trash, as one [write](#storage.backend.write) on the rows and the declaration together</must>
</rule>

<rule id="one_change_at_a_time" refs="system.backend">
<must>apply the declarations and steps of one namespace one at a time</must>
</rule>

<rule id="uninstall_keeps" refs="system.backend">
<when>a namespace is uninstalled without its data</when>
<must>keep its rows, history and sequences, and make its collections unknown until it declares them again</must>
</rule>

<rule id="purge_removes" refs="system.backend">
<when>a namespace is uninstalled with its data</when>
<must>remove its collections with every row, their history, their changes on the feed and their sequences, in one write</must>
</rule>
