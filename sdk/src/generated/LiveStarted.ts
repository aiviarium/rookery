
export type LiveStarted = { subscription: string, 
/**
 * The first page, unless resuming.
 */
rows: Record<string, unknown>[] | null, next: string | null, 
/**
 * With `include`: see `DataPage`.
 */
included?: Record<string, Record<string, unknown>>, 
/**
 * Changes after this seq are delivered.
 */
seq: number, };
