// The documents' one schema and Markdown converter. Client editors and Magpie's replica both import this, so a
// document means the same thing wherever it is read or written.

export type { BlockMarkdown } from "./blocks"
export { FRAGMENT } from "./fragment"
export {
  contentOf,
  type DocIndex,
  indexOf,
  nodeType,
  normalise,
  normaliseContent,
  type PMMark,
  type PMNode,
  plainText,
} from "./index-text"
export { parseMarkdown, type ToMarkdownOptions, toMarkdown } from "./markdown"
export {
  CALLOUT_TONES,
  DOCUMENT_SCHEME,
  entityUri,
  isDocumentUri,
  safeHref,
  safeImageSrc,
  schema,
} from "./schema"
