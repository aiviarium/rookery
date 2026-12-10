# The change feed and live queries {#feed}

Every committed row write leaves a change on one feed, numbered across all collections. A
namespace follows its collections' changes from a position it kept, and a live query keeps a
page current from them.

<term id="change">
One row write on the feed: its position, the namespace, collection and row, the operation
(`insert`, `update`, `delete`, `restore` or `purge`), the row's revision, space and person, when
it was written and by whom.
</term>

<term id="position">
A change's number on the feed: one more than the change before it, across every collection.
</term>

<term id="head">
The position of the newest change on the feed.
</term>

<rule id="change_per_write" refs="system.backend">
<must>add one [change](#storage.collections.feed.change) for each row a write inserts, changes, deletes, restores or purges, in the same write</must>
</rule>

<rule id="no_late_positions" refs="system.backend">
<must>make a [change](#storage.collections.feed.change) visible only once every change with a lower [position](#storage.collections.feed.position) is, and report as the [head](#storage.collections.feed.head) only a position up to which every change has committed</must>
<then>a follower that has read up to a position never finds a change below it later</then>
</rule>

<rule id="feed_kept_a_week" refs="system.backend">
<must>keep every change for at least 7 days, and drop older ones only from the oldest, remembering the position it dropped through</must>
</rule>

<rule id="feed_trimmed" refs="system.backend">
<must>refuse to follow from a position below the one it dropped through, with an outcome that names how far back the feed reaches</must>
</rule>

<rule id="follow_own" refs="system.backend">
<must>let a namespace, and Rookery's own work, follow 1 to 100 of its own collections, from a position or from the [head](#storage.collections.feed.head), and refuse another namespace's collections as [denied](#storage.backend.outcomes.denied)</must>
</rule>

<rule id="follow_with_rows" refs="system.backend">
<must>send each followed change in order of position with the row as it is when it is sent, or without a row when it is gone</must>
</rule>

<rule id="feed_signal" refs="system.backend">
<must>signal `data:<namespace>/<collection>` after a write that adds changes to that collection commits</must>
</rule>

## Live queries {#live}

<term id="live_query" aliases={["live query"]}>
A query that answers its first page and then each change to that page's rows: a row that
starts matching is added, a matching row that changes is changed, and a row that stops matching
or goes is removed.
</term>

<rule id="live_from_feed" refs="system.backend">
<must>keep a [live query](#storage.collections.feed.live.live_query) current from the changes after the [head](#storage.collections.feed.head) its first page was read at, judging each changed row against the query and the caller's reach as they are now</must>
</rule>

<rule id="live_reset" refs="system.backend">
<when>what the caller may read changes, the feed drops changes the query hasn't seen, or more than 1000 changes wait at once</when>
<must>tell the caller that the result was reset, and send a new first page</must>
</rule>

<rule id="live_without_signal" refs="system.backend">
<must>look for changes to a live query's collection at least every 2 seconds, also when no signal comes</must>
</rule>

<rule id="rookery_data_live_methods" refs="system.server">
<must>offer each `Live` method of `rookery.data` as its declaration gives it: `changes` at `use` answers every change of the caller's own collections, from a position, until the caller ends the call; `live` at `use` answers a query whose result stays current: its first page, then each change, until the caller ends the call</must>
</rule>
