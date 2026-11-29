
/**
 * The client half as the shell loads it.
 */
export type ClientInfo = { 
/**
 * `/plugins/<id>/client.js?v=<hash>`.
 */
script: string, styles?: string, hash: string, };
