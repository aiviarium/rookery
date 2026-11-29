
/**
 * One held slot of a lease.
 */
export type LeaseGrant = { key: string, 
/**
 * Grows with every grant, across all keys. Pass `{ key, token }` as a write's `if.lease` to fence it.
 */
token: number, slot: number, 
/**
 * `<plugin>/host` or `<plugin>.<service>/<replica>`.
 */
holder: string, 
/**
 * RFC 3339.
 */
expiresAt: string, };
