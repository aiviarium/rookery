import type { EnvUser } from "./EnvUser";
import type { TermSize } from "./TermSize";

/**
 * `terminals.open`: a terminal on a host, at its default shell when there is no command.
 */
export type TerminalOpen = { env: string, command?: Array<string>, cwd?: string, title?: string, 
/**
 * Environment variables for the command.
 */
vars?: { [key in string]: string }, size?: TermSize, 
/**
 * `agent` when absent; `operator` and `root` need manage on the host.
 */
user?: EnvUser, };
