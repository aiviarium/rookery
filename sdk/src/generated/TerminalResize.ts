import type { TermSize } from "./TermSize";

/**
 * `terminals.resize`: the size, as an active viewer would set it.
 */
export type TerminalResize = { id: string, size: TermSize, };
