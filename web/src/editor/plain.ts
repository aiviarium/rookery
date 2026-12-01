// Plain text in and out of a document: a line is a paragraph, so empty lines survive the trip, and a line break
// inside a paragraph comes out as a newline too.

import { Fragment, type Node, type Schema } from "prosemirror-model"

/** The document for this text. */
export function docFromText(schema: Schema, text: string): Node {
  const lines = text.replace(/\r\n?/g, "\n").split("\n")
  return schema.node(
    "doc",
    null,
    lines.map((l) => schema.node("paragraph", null, l ? [schema.text(l)] : [])),
  )
}

/** The text of a document or a slice's content: textblocks joined by newlines. */
export function textOf(node: Node | Fragment): string {
  const out: string[] = []
  const walk = (n: Node) => {
    if (n.isTextblock) {
      let line = ""
      n.forEach((c) => {
        if (c.isText) line += c.text
        else if (c.type.name === "hard_break") line += "\n"
        else if (c.type.name === "mention") line += `@${c.attrs.label}`
      })
      out.push(line)
    } else if (n.isLeaf) {
      if (n.type.name !== "text") out.push("")
    } else n.forEach(walk)
  }
  if (node instanceof Fragment) node.forEach(walk)
  else walk(node)
  return out.join("\n")
}
