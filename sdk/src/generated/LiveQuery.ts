import type { DataQuery } from "./DataQuery";

/**
 * `data.live`: runs the query and pushes `data.changed` for every later change to the collection in
 * the query's spaces that the caller may read. With `after` (the `seq` of an earlier subscription), it
 * resumes instead: no rows, then every change after that seq, or `reset` if the log no longer has them.
 */
export type LiveQuery = { query: DataQuery, after?: number, plugin?: string, collection: string, space?: string, };
