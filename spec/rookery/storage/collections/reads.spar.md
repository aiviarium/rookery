# Reading rows {#reads}

Finding, counting and aggregating the rows a caller may read, with a structured filter, search
and an order. The filter's recorded cases, a collection, rows, filters and the rows each
matches, are the same for every backend and for the matcher in memory.

<term id="filter">
A `where` in its JSON shape: an object whose keys are field names, each with a value or an
object of operators, combined with AND, or the keys `and` and `or` with a list of filters, or
`not` with one.
</term>

<term id="cursor">
What a page gives to ask for the next page of the same query: opaque to the caller.
</term>

## Who reads what {#visibility}

<rule id="readable_rows" refs="system.backend">
<must>limit every read to the rows the caller may read at the collection's read level: of a space-scoped collection, the rows of the spaces it may read, among those the query names; of a user-scoped collection, the person's own; of a global collection, the rows whose own resource it may read</must>
</rule>

<rule id="trash_apart" refs="system.backend">
<must>leave the rows in the trash out of every read, and read only them when the query asks for the trash, refusing that as [invalid](#storage.backend.outcomes.invalid) for a collection without one</must>
</rule>

## Filters {#filters}

| Operator                 | True when, for the row's value `v` and the filter's `x`                 |
| ------------------------ | ----------------------------------------------------------------------- |
| `eq: null`               | `v` is null or absent                                                   |
| `eq: x`                  | `v` isn't null and equals `x`                                           |
| `ne: null`               | `v` isn't null                                                          |
| `ne: x`                  | `v` is null, or differs from `x`                                        |
| `in: [x…]`               | `v` equals one of the values that aren't null, or `v` is null and the list holds null |
| `nin: [x…]`              | `in` is false                                                           |
| `lt`, `lte`, `gt`, `gte` | `v` isn't null and compares so with `x`, which isn't null               |
| `contains: x` or `[x…]`  | `v`, a list of references, holds every `x`                              |

<rule id="filter_two_valued" refs="system.backend">
<must>evaluate a [filter](#storage.collections.reads.filter) to true or false for every row, never to unknown, by the operators of the table, a scalar standing for `eq`, the operators of one object and the keys of one filter combined with AND, an empty `and` matching every row and an empty `or` none</must>
</rule>

<rule id="filter_fields" refs="system.backend">
<must>accept in a [filter](#storage.collections.reads.filter) every field of the collection and its [system fields](#storage.collections.schema.system_fields), and refuse an unknown field, an unknown operator, a bare list, a value its field's type doesn't allow, and an operator its type doesn't take as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="filter_types" refs="system.backend">
<must>compare filter values as their field's type compares them: text and enums by code point, numbers numerically, dates as dates, times as instants whatever their offset, ids as UUIDs whatever their case, references as their URI with a bare id under the field's `to`, and `json` and `richtext` values as equal when they hold equal values, numbers by value and maps whatever the order of their keys</must>
</rule>

<rule id="filter_operators_by_type" refs="system.backend">
<must>take `lt`, `lte`, `gt` and `gte` on no `boolean`, `json`, `richtext`, `refs`, `bytes` or `vector` field, `contains` only on `refs`, and on `bytes` and `vector` only a test for null</must>
</rule>

<rule id="filter_limits" refs="system.backend">
<must>refuse as [invalid](#storage.backend.outcomes.invalid) a filter with more than 256 keys, nested deeper than 16, or with more than 1000 values in an `in` or `nin`</must>
</rule>

## Search {#search}

<term id="word">
A longest run of Unicode letters and digits in a text, compared after case folding.
</term>

<rule id="search_matches" refs={[system.backend, storage.any_backend]}>
<must>match a search against the [words](#storage.collections.reads.search.word) of a row's fields marked `search`, and of the text of a `richtext` field's document, so that a row matches when it holds every word of the search, a phrase in quotes as consecutive words, any one side of an `or`, and no word that starts with `-`</must>
<rationale>Each database's full-text search splits text by rules of its own, so the contract fixes what a word is.</rationale>
</rule>

<rule id="no_search_in_logs" refs="system.backend">
<must>refuse a search of a [log](#storage.collections.schema.log) as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

## Order and pages {#order}

<rule id="order_fields" refs="system.backend">
<must>order rows by the fields a query names, each ascending or descending, then by `id`, or by `seq` in a log, and refuse ordering by a `json`, `richtext`, `refs`, `bytes` or `vector` field as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="order_by_relevance" refs="system.backend">
<while>a query searches and names no order</while>
<must>order its rows from the best match, by a measure of the backend's own, then by `id`</must>
</rule>

<rule id="page_limits" refs="system.backend">
<must>answer at most the limit a query asks for, 50 when it asks for none and never more than 1000, and a [cursor](#storage.collections.reads.cursor) while more rows follow</must>
</rule>

<rule id="cursor_continues" refs="system.backend">
<must>continue a query from a [cursor](#storage.collections.reads.cursor) after as many rows, in the query's order as it stands at the next read, as the pages before it held</must>
<then>a row written between two pages may be skipped or seen twice</then>
</rule>

<rule id="get_by_ids" refs="system.backend">
<must>answer the rows of up to 1000 ids that exist and the caller may read, leaving the others out, and refuse more as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="include_references" refs="system.backend">
<must>include with a page, when asked, the rows its reference fields point at in the entity collections of their schemes, at most 500 per field, as far as the caller may read them</must>
</rule>

<rule id="tree_walk" refs="system.backend">
<must>answer the ancestors of a row to its root and its descendants to a depth, in the order of the tree, at most 500 rows per page</must>
</rule>

<rule id="select_fields" refs="system.backend">
<must>answer only the fields a query selects, besides the system fields, and refuse an unknown one as [invalid](#storage.backend.outcomes.invalid)</must>
</rule>

<rule id="count_matches" refs="system.backend">
<must>count the rows a query's filter and search match among those the caller may read</must>
</rule>

<rule id="aggregates" refs="system.backend">
<must>compute `count`, `sum`, `avg`, `min` and `max` over the rows a query matches, grouped by the fields it names, in at most 1000 groups</must>
</rule>

<rule id="aggregate_against_row" refs="system.backend">
<must>let an aggregate join the rows of one other collection of the same app that refer to the same row by a ref field as each row does, as far as the caller may read them and as the join's own filter matches, compare a field of each row with one of the joined row's by `eq`, `lt`, `lte`, `gt` or `gte`, and group by that reference; a row with no joined row is left out</must>
<then>a count per referenced row, such as the unread messages of each conversation against the caller's read row, is one read</then>
</rule>

<rule id="rookery_data_rows_methods" refs="system.server">
<must>offer each `Rows` method of `rookery.data` as its declaration gives it: `aggregate` at `use` answers grouped counts, sums, averages and extremes over the rows the caller may read; `collections` at `use` answers the collections and their fields; `count` at `use` answers how many rows the caller may read match; `find` at `use` answers a page of the rows the caller may read that match; `get` at `use` answers rows by id, leaving out those the caller may not read; `history` at `use` answers a row's changes, field by field, newest first</must>
</rule>
