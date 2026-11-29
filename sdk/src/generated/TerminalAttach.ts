import type { TermSize } from "./TermSize";

/**
 * `terminals.attach`.
 */
export type TerminalAttach = { id: string, 
/**
 * Go on after this output offset. Absent on a first attach, which starts with the screen.
 */
after?: number, 
/**
 * The viewer's size, for the size rule.
 */
size?: TermSize, 
/**
 * Watch only: the viewer's input and size are ignored.
 */
readonly?: boolean, };
