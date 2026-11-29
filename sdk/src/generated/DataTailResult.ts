
/**
 * The rows, and the `seq` to continue from: the last row's, or `fromSeq` when there are none.
 */
export type DataTailResult = { rows: Record<string, unknown>[], seq: number, };
