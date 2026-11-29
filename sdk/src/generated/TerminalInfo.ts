import type { EnvUser } from "./EnvUser";
import type { Grant } from "./Grant";
import type { InputInfo } from "./InputInfo";
import type { TermSize } from "./TermSize";
import type { TerminalState } from "./TerminalState";

export type TerminalInfo = { id: string, 
/**
 * `terminal://<id>`.
 */
uri: string, 
/**
 * `env://<name>`.
 */
env: string, title: string, command: Array<string>, cwd?: string, 
/**
 * The owner's user id.
 */
owner?: string, user: EnvUser, state: TerminalState, exitCode?: number, size: TermSize, 
/**
 * Viewers attached now.
 */
viewers: number, 
/**
 * Output bytes so far, as far as the server has seen.
 */
offset: number, 
/**
 * RFC 3339.
 */
createdAt: string, 
/**
 * The session's id on the host.
 */
sessionId: string, 
/**
 * Recordings come later; always false.
 */
recording: boolean, 
/**
 * The caller's level on it: `use` for one's own, `manage` for another's on a host one
 * manages.
 */
level?: Grant, lastInput?: InputInfo, };
