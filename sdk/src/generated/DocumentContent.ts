
export type DocumentContent = { id: string, title: string, 
/**
 * ProseMirror JSON (`format: "json"`).
 */
content?: unknown, markdown?: string, text?: string, 
/**
 * How many top-level blocks the document has; block indexes in edits count these.
 */
blocks: number, };
