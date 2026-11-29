import type { CursorInfo } from "./CursorInfo";
import type { TermSize } from "./TermSize";

/**
 * The result of `terminals.screen`: the screen as the host keeps it.
 */
export type ScreenInfo = { size: TermSize, 
/**
 * One string per row; with `history`, the scrollback lines come first.
 */
lines: Array<string>, cursor: CursorInfo, 
/**
 * The output offset the server had seen when it asked.
 */
offset: number, ansi?: string, };
