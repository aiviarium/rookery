import type { DataQuery } from "./DataQuery";

/**
 * `data.find`, `data.count`.
 */
export type DataFind = { query: DataQuery, plugin?: string, collection: string, space?: string, };
