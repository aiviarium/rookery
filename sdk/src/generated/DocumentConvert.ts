
/**
 * `documents.convert`: Markdown to ProseMirror JSON in the shared editor's schema, or JSON to Markdown, with
 * the same converters documents use (`markdown` in, `content` out, or the other way). No document is needed:
 * for rich-text fields that sync with Markdown elsewhere (a comment from GitHub).
 */
export type DocumentConvert = { markdown?: string, content?: unknown, };
