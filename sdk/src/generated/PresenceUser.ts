
/**
 * One person with terminals running on a host.
 */
export type PresenceUser = { 
/**
 * The user's id.
 */
id: string, name: string, 
/**
 * Their terminals that run on the host.
 */
terminals: number, 
/**
 * The newest start among them, RFC 3339.
 */
since: string, };
