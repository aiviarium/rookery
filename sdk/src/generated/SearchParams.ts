
/**
 * `search.query`: ranked matches in titles and indexed text of what the caller may view. With no text,
 * what the caller opened last, then what changed last.
 */
export type SearchParams = { text: string, 
/**
 * Only these schemes.
 */
schemes?: Array<string>, 
/**
 * Only entities in these spaces (ids).
 */
spaces?: Array<string>, limit?: number, offset?: number, 
/**
 * Also count the matches per scheme, ignoring `schemes`, for a type filter.
 */
facets?: boolean, };
