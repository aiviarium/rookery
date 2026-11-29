
/**
 * One field-level change of a row (`data.history`).
 */
export type HistoryEntry = { 
/**
 * `insert`, `update`, `delete` or `restore`.
 */
op: string, rev: number, 
/**
 * Who acted: `user:<id>`, `agent:<id>`, ...
 */
principal: string, 
/**
 * The user an agent or service acted for.
 */
onBehalfOf: string | null, at: string, 
/**
 * `{ field: [from, to] }`; bytes use `{ changed: true }` without content.
 */
changes: Record<string, [unknown, unknown] | { changed: true }>, };
