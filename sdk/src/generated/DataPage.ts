
export type DataPage = { rows: Record<string, unknown>[], 
/**
 * The cursor of the next page, when there is one.
 */
next: string | null, 
/**
 * With `include`: the rows the page's `ref` and `refs` fields point to that the caller may read, by the
 * reference's value (an entity URI).
 */
included?: Record<string, Record<string, unknown>>, };
