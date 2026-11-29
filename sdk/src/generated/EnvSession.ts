
/**
 * A session on a host.
 */
export type EnvSession = { id: string, 
/**
 * `terminal` or `process`.
 */
kind: string, title: string, command: Array<string>, user: string, started: string, ended?: string, exitCode?: number, lost: boolean, 
/**
 * The terminal it is, when it is one the caller may see.
 */
terminal?: string, 
/**
 * Whether it is already a terminal, the caller's or not.
 */
adopted: boolean, preview?: string, };
