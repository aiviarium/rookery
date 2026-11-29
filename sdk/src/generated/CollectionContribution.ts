import type { AgentAccess } from "./AgentAccess";
import type { CollectionAccess } from "./CollectionAccess";
import type { CollectionDisplay } from "./CollectionDisplay";
import type { CollectionEntity } from "./CollectionEntity";
import type { CollectionKind } from "./CollectionKind";
import type { CollectionPartition } from "./CollectionPartition";
import type { CollectionRetention } from "./CollectionRetention";
import type { CollectionScope } from "./CollectionScope";
import type { FieldContribution } from "./FieldContribution";

/**
 * A collection, as `docs/data.md` describes it. The kernel hands it to the store as it is.
 */
export type CollectionContribution = { name: string, scope?: CollectionScope, entity?: CollectionEntity, access?: CollectionAccess, history: boolean, trash: boolean, fields: Array<FieldContribution>, indexes: Array<Array<string>>, unique: Array<Array<string>>, 
/**
 * `regular`, or `log`: append-only rows with a per-collection `seq`, partitioned by `created_at`, with no
 * change log, history, trash, entities, search or unique constraints (`docs/data.md`).
 */
kind?: CollectionKind, 
/**
 * Log collections: whole partitions older than this many days are dropped.
 */
retention?: CollectionRetention, 
/**
 * Log collections: the span of one partition, `day` (the default) or `month`.
 */
partition?: CollectionPartition, 
/**
 * The collection can be shown by generic views of rows, such as the inline database block of the docs
 * plugin. The store ignores it.
 */
display?: CollectionDisplay, 
/**
 * Makes the collection available to agent sessions through the generic data tools, under the session
 * user's access (`docs/plugins.md`, "Agent access"): `read` finds and gets rows, `write` also creates and
 * updates them and runs the declared actions. The store ignores it.
 */
agents?: AgentAccess, };
