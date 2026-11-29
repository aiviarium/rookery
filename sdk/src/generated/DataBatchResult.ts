
export type DataBatchResult = { 
/**
 * The row after each operation, `null` after a hard delete.
 */
rows: Array<Record<string, unknown> | null>, };
