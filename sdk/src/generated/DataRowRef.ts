
/**
 * `data.get`, `data.delete`, `data.restore`, `data.history`: one row.
 */
export type DataRowRef = { id: string, 
/**
 * `data.get`: look in the trash.
 */
trashed?: boolean, 
/**
 * `data.history`: at most this many entries.
 */
limit?: number, 
/**
 * Makes a retried write answer as the first one did, instead of writing again, for a day.
 */
idempotencyKey?: string, plugin?: string, collection: string, space?: string, };
