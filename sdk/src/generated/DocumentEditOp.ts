
/**
 * One server-side edit. Blocks are the document's top-level nodes, counted from 0. Content is ProseMirror
 * JSON (a node, a list of nodes, or a `doc`) or Markdown.
 */
export type DocumentEditOp = { "op": "insert", at?: number, content?: unknown, markdown?: string, } | { "op": "replaceBlocks", from: number, to: number, content?: unknown, markdown?: string, } | { "op": "deleteBlocks", from: number, to: number, } | { "op": "replaceText", block: number, from: number, to: number, text: string, } | { "op": "appendMarkdown", markdown: string, } | { "op": "setContent", content?: unknown, markdown?: string, };
