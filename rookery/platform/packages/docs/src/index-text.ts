// What documents add for the index and for content from outside: tables repaired to block cells, plain text,
// and the title, text, mentions and blobs an index takes. It works on ProseMirror JSON so anything can be
// normalised before a schema sees it.

import type { Node } from "prosemirror-model"
import { schema } from "./schema"

/** A ProseMirror JSON node. */
export interface PMNode {
  type: string
  attrs?: Record<string, unknown>
  content?: PMNode[]
  text?: string
  marks?: PMMark[]
}

export interface PMMark {
  type: string
  attrs?: Record<string, unknown>
}

/** What the index takes from a document. */
export interface DocIndex {
  title: string
  text: string
  mentions: string[]
  blobs: string[]
}

const TEXTBLOCKS = ["paragraph", "heading", "code_block"]
const CONTAINERS = ["blockquote", "callout"]
const ATOM_BLOCKS = ["horizontal_rule", "image", "file", "plugin_block"]
const LISTS: Record<string, string> = {
  bullet_list: "list_item",
  ordered_list: "list_item",
  task_list: "task_item",
}
const INLINE_ATOMS = ["mention", "hard_break"]
const TOGGLE = "toggle"
const MARKS = ["strong", "em", "underline", "strike", "code", "link"]

function isBlock(t: string): boolean {
  return (
    TEXTBLOCKS.includes(t) ||
    CONTAINERS.includes(t) ||
    ATOM_BLOCKS.includes(t) ||
    t in LISTS ||
    t === "table" ||
    t === TOGGLE
  )
}

export function nodeType(v: unknown): string {
  return v && typeof v === "object" && typeof (v as PMNode).type === "string" ? (v as PMNode).type : ""
}

function isInline(v: PMNode): boolean {
  const t = nodeType(v)
  return t === "text" || INLINE_ATOMS.includes(t)
}

export function contentOf(n: PMNode | undefined): PMNode[] {
  return Array.isArray(n?.content) ? n.content : []
}

function text(s: string): PMNode {
  return { type: "text", text: s }
}

function paragraph(content: PMNode[] = []): PMNode {
  return content.length === 0 ? { type: "paragraph" } : { type: "paragraph", content }
}

/** Content given as a `doc`, a node, a list of nodes or a string, as top-level blocks the schema holds. */
export function normaliseContent(v: unknown): PMNode {
  let nodes: PMNode[]
  if (Array.isArray(v)) nodes = v as PMNode[]
  else if (typeof v === "string") nodes = [paragraph([text(v)])]
  else if (v && typeof v === "object") nodes = nodeType(v) === "doc" ? contentOf(v as PMNode) : [v as PMNode]
  else nodes = []
  return { type: "doc", content: normalizeBlocks(nodes) }
}

/** Blocks: inline runs are wrapped in paragraphs, unknown nodes become paragraphs of their text. */
export function normalizeBlocks(nodes: PMNode[]): PMNode[] {
  const out: PMNode[] = []
  let inline: PMNode[] = []
  for (const n of nodes) {
    if (!n || typeof n !== "object") continue
    if (isInline(n)) {
      inline.push(...normalizeInline([n]))
      continue
    }
    if (inline.length > 0) {
      out.push(paragraph(inline))
      inline = []
    }
    out.push(normalizeBlock(n))
  }
  if (inline.length > 0) out.push(paragraph(inline))
  return out
}

function withContent(n: PMNode, content: PMNode[]): PMNode {
  const o: PMNode = { type: nodeType(n) }
  if (n.attrs && typeof n.attrs === "object" && Object.keys(n.attrs).length > 0) o.attrs = n.attrs
  if (content.length > 0) o.content = content
  return o
}

function normalizeBlock(n: PMNode): PMNode {
  const t = nodeType(n)
  if (!isBlock(t)) {
    const s = textOf(n)
    return paragraph(s ? [text(s)] : [])
  }
  if (t === "code_block") {
    const s = contentOf(n)
      .map((c) => (typeof c.text === "string" ? c.text : ""))
      .join("")
    return withContent(n, s ? [text(s)] : [])
  }
  if (TEXTBLOCKS.includes(t)) return withContent(n, normalizeInline(contentOf(n)))
  if (CONTAINERS.includes(t)) {
    const c = normalizeBlocks(contentOf(n))
    if (c.length === 0) c.push(paragraph())
    return withContent(n, c)
  }
  if (t === TOGGLE) {
    const c = normalizeBlocks(contentOf(n))
    if (nodeType(c[0]) !== "paragraph") c.unshift(paragraph())
    return { type: TOGGLE, attrs: { open: n.attrs?.open === true }, content: c }
  }
  if (t in LISTS) {
    const item = LISTS[t]
    const items = contentOf(n).map((c) => {
      const inner = nodeType(c) === "list_item" || nodeType(c) === "task_item" ? contentOf(c) : [c]
      const blocks = normalizeBlocks(inner)
      if (nodeType(blocks[0]) !== "paragraph") blocks.unshift(paragraph())
      const it: PMNode = { type: item }
      if (item === "task_item") it.attrs = { checked: c.attrs?.checked === true }
      it.content = blocks
      return it
    })
    if (items.length === 0) items.push({ type: item, content: [{ type: "paragraph" }] })
    return withContent(n, items)
  }
  if (t === "table") {
    const rows = contentOf(n)
      .filter((r) => nodeType(r) === "table_row")
      .map((r) => {
        const cells = contentOf(r).map((c) => {
          const kind = nodeType(c) === "table_header" ? "table_header" : "table_cell"
          const blocks = normalizeBlocks(contentOf(c))
          if (blocks.length === 0) blocks.push(paragraph())
          const o: PMNode = { type: kind }
          if (c.attrs) o.attrs = c.attrs
          o.content = blocks
          return o
        })
        return { type: "table_row", content: cells } as PMNode
      })
      .filter((r) => contentOf(r).length > 0)
    if (rows.length === 0) return paragraph()
    return withContent(n, rows)
  }
  // Atom blocks keep their attributes and lose any content.
  return withContent(n, [])
}

function normalizeInline(nodes: PMNode[]): PMNode[] {
  const out: PMNode[] = []
  for (const n of nodes) {
    switch (nodeType(n)) {
      case "text": {
        const s = typeof n.text === "string" ? n.text : ""
        if (!s) break
        const o: PMNode = { type: "text", text: s }
        const ms = (Array.isArray(n.marks) ? n.marks : []).filter((m) => MARKS.includes(nodeType(m)))
        if (ms.length > 0) o.marks = ms
        out.push(o)
        break
      }
      case "mention":
      case "hard_break":
        out.push(withContent(n, []))
        break
      default: {
        const s = textOf(n)
        if (s) out.push(text(s))
      }
    }
  }
  return out
}

/** A node's plain text: text concatenated, blocks separated by newlines, mentions by their label. */
function textOf(node: PMNode): string {
  const out = { s: "" }
  walkText(node, out, 0)
  return out.s.trim()
}

function walkText(node: PMNode, out: { s: string }, depth: number) {
  if (depth > 64) return
  switch (nodeType(node)) {
    case "text":
      if (typeof node.text === "string") out.s += node.text
      return
    case "mention": {
      const l = node.attrs?.label
      if (typeof l === "string") out.s += l
      return
    }
    case "hard_break":
      out.s += "\n"
      return
    case "image":
    case "file": {
      const a = node.attrs ?? {}
      const s = typeof a.alt === "string" ? a.alt : typeof a.name === "string" ? a.name : ""
      out.s += s
      return
    }
    case "plugin_block":
      return
  }
  const content = contentOf(node)
  const inline = content.every(isInline)
  for (const c of content) {
    walkText(c, out, depth + 1)
    if (!inline && !out.s.endsWith("\n")) out.s += "\n"
  }
}

/** The document's title: the first block's text, first line, at most 120 characters. */
function titleOf(blocks: PMNode[]): string {
  for (const b of blocks) {
    const line = textOf(b)
      .split("\n")
      .map((l) => l.trim())
      .find((l) => l !== "")
    if (line) return [...line].slice(0, 120).join("")
  }
  return ""
}

/** Entity URIs the document references, in order, once each: mentions, and the blobs of images and files. */
function references(node: PMNode, out: string[], blobs: string[], depth = 0) {
  if (depth > 64) return
  const a = node.attrs
  const t = nodeType(node)
  const uri = t === "mention" ? a?.uri : t === "image" || t === "file" ? a?.blob : undefined
  if (typeof uri === "string" && uri.includes("://") && !out.includes(uri)) {
    out.push(uri)
    if (t !== "mention") blobs.push(uri)
  }
  for (const c of contentOf(node)) references(c, out, blobs, depth + 1)
}

/**
 * The document with tables repaired and blocks the schema cannot hold normalised away. It is the same repair
 * content from outside gets before it is stored, so the editor never drops it silently.
 */
export function normalise(doc: Node): Node {
  const json = doc.toJSON() as PMNode
  return schema.nodeFromJSON(normaliseContent(json))
}

/** The document's whole plain text. */
export function plainText(doc: Node): string {
  return textOf(doc.toJSON() as PMNode)
}

/** What the index takes from the document. */
export function indexOf(doc: Node): DocIndex {
  const json = doc.toJSON() as PMNode
  const blocks = contentOf(json)
  const refs: string[] = []
  const blobs: string[] = []
  references(json, refs, blobs)
  return {
    title: titleOf(blocks),
    text: textOf(json),
    mentions: refs.filter((u) => !blobs.includes(u)),
    blobs,
  }
}
