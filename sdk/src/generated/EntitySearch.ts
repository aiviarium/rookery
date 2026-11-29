
/**
 * `entities.search`: the mention picker and global search. Only what the caller may view.
 */
export type EntitySearch = { text: string, schemes?: Array<string>, 
/**
 * Only entities in this space (id).
 */
space?: string, limit?: number, };
