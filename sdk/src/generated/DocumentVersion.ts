
/**
 * A saved state of a document.
 */
export type DocumentVersion = { id: string, documentId: string, 
/**
 * `named` (someone saved it), `auto` (periodic, and when an editing session ends) or `restore` (the
 * state just before a restore).
 */
kind: string, name?: string, 
/**
 * The principal that made it.
 */
createdBy?: string, createdAt: string, 
/**
 * Bytes of the stored state.
 */
size: number, };
