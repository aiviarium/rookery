
/**
 * `nearest`: the rows closest to a query vector.
 */
export type NearestQuery = { 
/**
 * A `vector` field.
 */
field: string, 
/**
 * The query vector; its length is the field's dimensions.
 */
to: Array<number>, 
/**
 * Only rows at most this far away, in the field's metric (cosine and l2 distance; for `ip` the negative
 * inner product).
 */
maxDistance?: number, };
