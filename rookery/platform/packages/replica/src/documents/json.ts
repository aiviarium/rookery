// The Yjs half of a document's ProseMirror JSON: how the editor's fragment is read and written. The schema,
// Markdown and index live in @aiviarium/magpie-docs; this is only what y-prosemirror lays out.
import { nodeType, type PMNode } from "@aiviarium/magpie-docs"
import * as Y from "yjs"

export { contentOf, FRAGMENT, nodeType, type PMNode } from "@aiviarium/magpie-docs"

export function text(s: string): PMNode {
  return { type: "text", text: s }
}

export function paragraph(content: PMNode[] = []): PMNode {
  return content.length === 0 ? { type: "paragraph" } : { type: "paragraph", content }
}

function sortedObject(o: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const k of Object.keys(o).sort()) out[k] = o[k]
  return out
}

function markName(attr: string): string {
  const i = attr.lastIndexOf("--")
  return i >= 0 && attr.length - i - 2 === 8 ? attr.slice(0, i) : attr
}

function elementJSON(el: Y.XmlElement): PMNode {
  const node: PMNode = { type: el.nodeName }
  const attrs = el.getAttributes() as Record<string, unknown>
  delete attrs.ychange
  if (Object.keys(attrs).length > 0) node.attrs = sortedObject(attrs)
  const content = childrenJSON(el)
  if (content.length > 0) node.content = content
  return node
}

function textJSON(t: Y.XmlText): PMNode[] {
  const out: PMNode[] = []
  for (const d of t.toDelta() as { insert: unknown; attributes?: Record<string, unknown> }[]) {
    if (typeof d.insert !== "string" || d.insert === "") continue
    const node: PMNode = { type: "text", text: d.insert }
    if (d.attributes) {
      const marks: PMNode["marks"] = []
      for (const [name, v] of Object.entries(d.attributes)) {
        if (name === "ychange") continue
        const m = { type: markName(name) } as NonNullable<PMNode["marks"]>[number]
        if (v && typeof v === "object" && Object.keys(v).length > 0) m.attrs = v as Record<string, unknown>
        marks!.push(m)
      }
      marks!.sort((a, b) => (a.type < b.type ? -1 : a.type > b.type ? 1 : 0))
      if (marks!.length > 0) node.marks = marks
    }
    out.push(node)
  }
  return out
}

function childrenJSON(parent: Y.XmlFragment | Y.XmlElement): PMNode[] {
  const out: PMNode[] = []
  for (const child of parent.toArray()) {
    if (child instanceof Y.XmlElement) out.push(elementJSON(child))
    else if (child instanceof Y.XmlText) out.push(...textJSON(child))
  }
  return out
}

/** The document as ProseMirror JSON: `{ type: "doc", content: [...] }`. */
export function toJSON(frag: Y.XmlFragment): PMNode {
  return { type: "doc", content: childrenJSON(frag) }
}

function marksAttrs(n: PMNode): Record<string, unknown> {
  const attrs: Record<string, unknown> = {}
  for (const m of n.marks ?? []) {
    const name = nodeType(m)
    if (name) attrs[name] = m.attrs ?? {}
  }
  return attrs
}

function insertTextRun(parent: Y.XmlFragment | Y.XmlElement, index: number, run: PMNode[]) {
  const t = new Y.XmlText()
  parent.insert(index, [t])
  let at = 0
  for (const n of run) {
    const s = typeof n.text === "string" ? n.text : ""
    if (s === "") continue
    t.insert(at, s, marksAttrs(n))
    at += s.length // Yjs counts UTF-16 code units, as ProseMirror does
  }
}

function insertChildren(parent: Y.XmlFragment | Y.XmlElement, index: number, nodes: PMNode[]) {
  let run: PMNode[] = []
  const flush = () => {
    if (run.length === 0) return
    insertTextRun(parent, index, run)
    index++
    run = []
  }
  for (const n of nodes) {
    if (nodeType(n) === "text") {
      run.push(n)
      continue
    }
    flush()
    const el = new Y.XmlElement(nodeType(n))
    parent.insert(index, [el])
    for (const [k, v] of Object.entries(n.attrs ?? {}))
      if (v !== null && v !== undefined) el.setAttribute(k, v as never)
    if (n.content) insertChildren(el, 0, n.content)
    index++
  }
  flush()
}

/** Inserts block nodes into the fragment at `index`. Call it inside a transaction. */
export function insertBlocks(frag: Y.XmlFragment, index: number, blocks: PMNode[]) {
  insertChildren(frag, index, blocks)
}
