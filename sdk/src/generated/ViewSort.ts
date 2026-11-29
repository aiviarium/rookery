import type { SortDir } from "./SortDir";

/**
 * One level of a sort: a field and a direction.
 */
export type ViewSort = { field: string, dir: SortDir, };
