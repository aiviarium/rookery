
/**
 * `documents.restore`: makes the document what it was in a version. The current state is saved as a
 * `restore` version first; the change reaches everyone in the document as an ordinary edit. Needs `use`.
 */
export type DocumentRestore = { id: string, version: string, };
