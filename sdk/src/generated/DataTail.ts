
/**
 * `data.tail`: the rows of a log collection after a `seq`, oldest first.
 */
export type DataTail = { 
/**
 * Rows with a larger `seq`; 0 reads from the start.
 */
fromSeq?: number, where?: Record<string, unknown>, 
/**
 * At most this many (default and most 1,000).
 */
limit?: number, select?: Array<string>, spaces?: Array<string>, plugin?: string, collection: string, space?: string, };
