import type { ImportMode } from "./ImportMode";

/**
 * `data.import`: up to 500 rows, one transaction.
 */
export type DataImport = { rows: Record<string, unknown>[], 
/**
 * `insert` (the default) or `upsert` on `on`.
 */
mode: ImportMode, 
/**
 * `upsert`: the unique key.
 */
on?: Array<string>, 
/**
 * Makes a retried write answer as the first one did, instead of writing again, for a day.
 */
idempotencyKey?: string, plugin?: string, collection: string, space?: string, };
