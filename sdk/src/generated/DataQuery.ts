import type { NearestQuery } from "./NearestQuery";

/**
 * A structured query (the filter is in `crates/rookery-filter/FILTER.md`).
 */
export type DataQuery = { where?: Record<string, unknown>, 
/**
 * `["field", "desc"]` or `"field"`.
 */
orderBy?: Array<string | [string, "asc" | "desc"]>, limit?: number, 
/**
 * The previous page's `next`.
 */
after?: string, 
/**
 * Full-text search over the fields marked `search`.
 */
search?: string, 
/**
 * Query these spaces (ids) instead of the current one.
 */
spaces?: Array<string>, 
/**
 * Only rows in the trash.
 */
trashed?: boolean, 
/**
 * The declared fields to return; the system fields are always there. Without it, every field but `bytes`
 * and `vector` ones, which are returned only when named.
 */
select?: Array<string>, 
/**
 * Vector search: the rows nearest `to` by the field's metric, each with `_distance`. Replaces `orderBy`,
 * `after` and `search`; `limit` is at most 200.
 */
nearest?: NearestQuery, 
/**
 * Up to five `ref` or `refs` fields whose rows come back beside the page, in `included`.
 */
include?: Array<string>, };
