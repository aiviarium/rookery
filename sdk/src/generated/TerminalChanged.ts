import type { TerminalInfo } from "./TerminalInfo";

/**
 * The event `rookery/terminals.changed`: a terminal's title, state, size or viewers changed. Sent
 * to those who may see it, with their level.
 */
export type TerminalChanged = { terminal: TerminalInfo, };
