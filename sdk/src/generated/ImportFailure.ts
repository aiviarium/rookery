
/**
 * A row `data.import` did not write, by its position in `rows`.
 */
export type ImportFailure = { index: number, 
/**
 * The Rookery error code: `INVALID`, `CONFLICT`, `NOT_FOUND`.
 */
code: string, message: string, details?: Record<string, unknown>, };
