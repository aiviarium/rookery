
/**
 * `terminals.screen`.
 */
export type ScreenQuery = { id: string, 
/**
 * Up to this many lines of scrollback before the screen.
 */
history?: number, 
/**
 * The screen as escape sequences in `ansi`.
 */
ansi?: boolean, };
