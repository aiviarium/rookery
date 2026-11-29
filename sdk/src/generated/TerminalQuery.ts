
/**
 * `terminals.list`: the caller's terminals, newest first.
 */
export type TerminalQuery = { 
/**
 * Only those on this host.
 */
env?: string, 
/**
 * Also the last 50 that ended.
 */
ended?: boolean, 
/**
 * Also other people's, on the hosts the caller manages.
 */
all?: boolean, };
