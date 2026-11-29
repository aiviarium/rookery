import type { EnvUser } from "./EnvUser";

/**
 * `env.process`: a process with piped stdio on a host. The stream it opens carries, from the
 * server, frames whose first byte is the tag: `1` stdout, `2` stderr, `3` exit (JSON
 * `ProcessExit`). Bytes written to the stream go to stdin; `streams.eof` closes stdin; closing
 * the stream ends the process.
 */
export type ProcessStart = { env: string, 
/**
 * The words of the command: a program and its arguments, not a shell line.
 */
command: Array<string>, 
/**
 * An absolute folder inside the host's roots.
 */
cwd?: string, 
/**
 * Variables for the command, which the host adds to the agent's own environment.
 */
vars?: { [key in string]: string }, 
/**
 * `agent` unless the caller has manage on the host.
 */
user?: EnvUser, 
/**
 * Ends the process after this long. Default 1 hour, at most 1 hour.
 */
timeoutMs?: number, };
