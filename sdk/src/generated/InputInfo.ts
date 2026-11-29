
/**
 * Who last typed into a terminal.
 */
export type InputInfo = { 
/**
 * `user:<id>` or another principal.
 */
principal: string, name?: string, 
/**
 * Unix ms.
 */
at: number, 
/**
 * `viewer`, from an attached viewer, or `automation`, from `terminals.write`.
 */
via: string, bytes: number, };
