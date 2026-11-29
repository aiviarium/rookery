
/**
 * The result of `env.exec`. It carries what fits the budget of a message, and the start of
 * the rest is left out when `truncated` says so.
 */
export type ExecResult = { 
/**
 * The exit code, absent when the command was killed without one.
 */
exitCode?: number, 
/**
 * The command ended with the host's controller, not by itself.
 */
lost?: boolean, 
/**
 * It wrote more than the result carries, or the host dropped what it wrote before this
 * call could read it, so `stdout` and `stderr` are not all of it.
 */
truncated?: boolean, 
/**
 * As text, invalid UTF-8 replaced.
 */
stdout: string, stderr: string, };
