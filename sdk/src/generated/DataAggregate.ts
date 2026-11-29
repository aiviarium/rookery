import type { AggregateMeasure } from "./AggregateMeasure";
import type { GroupKey } from "./GroupKey";

/**
 * `data.aggregate`: grouped counts, sums and extremes over the rows the caller may read.
 */
export type DataAggregate = { where?: Record<string, unknown>, 
/**
 * Up to three keys; a date or datetime field can be bucketed by `day`, `week` (Monday) or `month` in UTC.
 */
groupBy?: Array<GroupKey>, 
/**
 * Up to twenty, by name; each has exactly one function.
 */
measures: { [key in string]: AggregateMeasure }, 
/**
 * Group keys and measures by name, `"n"` or `["n", "desc"]`.
 */
orderBy?: Array<string | [string, "asc" | "desc"]>, 
/**
 * Keep this many groups (at most 1,000). Without it, more than 1,000 groups is an error.
 */
limit?: number, spaces?: Array<string>, plugin?: string, collection: string, space?: string, };
