import type { DocumentAuthor } from "./DocumentAuthor";
import type { DocumentEditOp } from "./DocumentEditOp";

/**
 * `documents.edit`: applies the operations in order, in one Yjs transaction, as a participant of its own
 * (the caller's principal), so the people in the document see the author's presence and the edit merges
 * with theirs. Needs `use`.
 */
export type DocumentEdit = { id: string, ops: Array<DocumentEditOp>, author?: DocumentAuthor, };
