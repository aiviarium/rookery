// Markdown for the blocks feature, as GitHub writes it and the documents read it (host/src/documents/markdown.ts):
// callouts are alerts (> [!NOTE]), to-dos are - [ ] and - [x], tables are GitHub tables with the first row as the
// header, and an image is a block of its own. markdown-it's tokens are rewritten into these before ProseMirror's
// parser sees them.

import type MarkdownIt from "markdown-it"
import type { Token } from "markdown-it"

type Md = ReturnType<typeof MarkdownIt>

import type { MarkdownSerializer, MarkdownSerializerState } from "prosemirror-markdown"
import type { Node } from "prosemirror-model"

const ALERTS: Record<string, string> = { NOTE: "info", IMPORTANT: "info", TIP: "success", WARNING: "warning", CAUTION: "danger" }
const TONE_ALERT: Record<string, string> = { info: "NOTE", success: "TIP", warning: "WARNING", danger: "CAUTION" }

type Tok = typeof Token

/** The index of the token that closes the one at `i`. */
function closing(tokens: Token[], i: number): number {
  const open = tokens[i]!
  const type = open.type.replace(/_open$/, "_close")
  for (let j = i + 1; j < tokens.length; j++) if (tokens[j]!.type === type && tokens[j]!.level === open.level) return j
  return tokens.length - 1
}

/** Drops the inline children up to and with the first line break, and returns whether any are left. */
function dropFirstLine(inline: Token): boolean {
  const kids = inline.children ?? []
  const br = kids.findIndex((k) => k.type === "softbreak" || k.type === "hardbreak")
  inline.children = br < 0 ? [] : kids.slice(br + 1)
  inline.content = inline.content.replace(/^[^\n]*\n?/, "")
  return inline.children.length > 0
}

function callouts(tokens: Token[]) {
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i]!.type !== "blockquote_open") continue
    const inline = tokens[i + 2]
    if (tokens[i + 1]?.type !== "paragraph_open" || inline?.type !== "inline") continue
    const m = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\][ \t]*(?:\n|$)/i.exec(inline.content)
    if (!m) continue
    const end = closing(tokens, i)
    tokens[i]!.type = "callout_open"
    tokens[i]!.attrSet("tone", ALERTS[m[1]!.toUpperCase()]!)
    tokens[end]!.type = "callout_close"
    // A callout whose first paragraph was only the marker loses that paragraph.
    if (!dropFirstLine(inline)) tokens.splice(i + 1, 3)
  }
}

const TASK = /^\[([ xX])\](?:[ \t]+|$)/

function tasks(tokens: Token[]) {
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i]!.type !== "bullet_list_open") continue
    const end = closing(tokens, i)
    const level = tokens[i]!.level + 1
    const items: number[] = []
    for (let j = i + 1; j < end; j++) if (tokens[j]!.type === "list_item_open" && tokens[j]!.level === level) items.push(j)
    const isTask = (j: number) => tokens[j + 1]?.type === "paragraph_open" && TASK.test(tokens[j + 2]?.content ?? "")
    if (!items.length || !items.every(isTask)) continue
    tokens[i]!.type = "task_list_open"
    tokens[end]!.type = "task_list_close"
    for (const j of items) {
      const inline = tokens[j + 2]!
      const m = TASK.exec(inline.content)!
      tokens[j]!.type = "task_item_open"
      tokens[j]!.attrSet("checked", m[1] === " " ? "" : "x")
      tokens[closing(tokens, j)]!.type = "task_item_close"
      inline.content = inline.content.slice(m[0].length)
      const first = inline.children?.[0]
      if (first?.type === "text") first.content = first.content.replace(TASK, "")
    }
  }
}

/** A table cell's inline content goes into a paragraph: cells hold blocks, as in the documents. */
function cellParagraphs(tokens: Token[], T: Tok) {
  for (let i = tokens.length - 1; i >= 0; i--) {
    const t = tokens[i]!
    if (t.type !== "inline" || !/^t[hd]_open$/.test(tokens[i - 1]?.type ?? "")) continue
    const open = new T("paragraph_open", "p", 1)
    const close = new T("paragraph_close", "p", -1)
    tokens.splice(i, 1, open, t, close)
  }
}

/** Images become blocks of their own, between the paragraphs of the text around them. */
function imageBlocks(tokens: Token[], T: Tok) {
  for (let i = tokens.length - 1; i >= 1; i--) {
    const inline = tokens[i]!
    if (inline.type !== "inline" || tokens[i - 1]!.type !== "paragraph_open" || !inline.children?.some((c) => c.type === "image"))
      continue
    const out: Token[] = []
    let run: Token[] = []
    const flush = () => {
      // The text either side of an image loses the spaces next to it.
      while (run[0]?.type === "softbreak") run.shift()
      while (run.at(-1)?.type === "softbreak") run.pop()
      if (run[0]?.type === "text") run[0].content = run[0].content.trimStart()
      if (run.at(-1)?.type === "text") run.at(-1)!.content = run.at(-1)!.content.trimEnd()
      if (run.some((c) => c.type !== "text" || c.content)) {
        const p = new T("inline", "", 0)
        p.children = run
        p.content = run.map((c) => c.content).join("")
        out.push(new T("paragraph_open", "p", 1), p, new T("paragraph_close", "p", -1))
      }
      run = []
    }
    for (const c of inline.children) {
      if (c.type !== "image") {
        run.push(c)
        continue
      }
      flush()
      const img = new T("image_block", "img", 0)
      img.attrSet("src", String(c.attrGet("src") ?? ""))
      img.attrSet("title", String(c.attrGet("title") ?? ""))
      img.content = (c.children ?? []).map((k) => k.content).join("") || c.content
      out.push(img)
    }
    flush()
    tokens.splice(i - 1, 3, ...out)
  }
}

/** Adds the block rules to a markdown-it that has tables on. */
export function blockRules(md: Md) {
  md.core.ruler.push("rookery_blocks", (state: { tokens: Token[]; Token: Tok }) => {
    callouts(state.tokens)
    tasks(state.tokens)
    cellParagraphs(state.tokens, state.Token)
    imageBlocks(state.tokens, state.Token)
  })
}

/** The parser's token specs for the blocks. */
export const blockTokens = {
  callout: { block: "callout", getAttrs: (t: Token) => ({ tone: t.attrGet("tone") || "info" }) },
  task_list: { block: "task_list" },
  task_item: { block: "task_item", getAttrs: (t: Token) => ({ checked: t.attrGet("checked") === "x" }) },
  table: { block: "table" },
  thead: { ignore: true },
  tbody: { ignore: true },
  tr: { block: "table_row" },
  th: { block: "table_header" },
  td: { block: "table_cell" },
  image_block: {
    node: "image",
    noCloseToken: true,
    getAttrs: (t: Token) => {
      const src = String(t.attrGet("src") || "")
      // A blob the hub keeps, as the documents write it (/blobs/<id>), is blob://<id>.
      const id = src.startsWith("/blobs/") ? src.slice(7).split(/[?#]/)[0] : ""
      return { src, alt: t.content || "", title: t.attrGet("title") || null, blob: id ? `blob://${id}` : null }
    },
  },
}

const cell = (s: string) => s.trim().replace(/\n+/g, " ").replace(/\|/g, "\\|") || " "

/** The serializer's functions for the blocks; `inner` writes a fragment of blocks as Markdown. */
export function blockWriters(inner: () => MarkdownSerializer) {
  type W = (state: MarkdownSerializerState, node: Node, parent: Node, index: number) => void
  const w: Record<string, W> = {
    callout(state, node) {
      state.wrapBlock("> ", null, node, () => {
        state.write(`[!${TONE_ALERT[node.attrs.tone] ?? "NOTE"}]`)
        state.ensureNewLine()
        state.renderContent(node)
      })
    },
    task_list(state, node) {
      state.renderList(node, "  ", (i) => (node.child(i).attrs.checked ? "- [x] " : "- [ ] "))
    },
    task_item(state, node) {
      state.renderContent(node)
    },
    image(state, node) {
      const title = node.attrs.title ? ` "${String(node.attrs.title).replace(/"/g, '\\"')}"` : ""
      state.write(
        `![${state.esc(node.attrs.alt || "")}](${String(node.attrs.src).replace(/[()\s]/g, encodeURIComponent)}${title})`,
      )
      state.closeBlock(node)
    },
    table(state, node) {
      const schema = node.type.schema
      const rows: string[][] = []
      node.forEach((row) => {
        const cells: string[] = []
        row.forEach((c) => {
          cells.push(cell(inner().serialize(schema.topNodeType.create(null, c.content), { tightLists: true })))
        })
        rows.push(cells)
      })
      const width = Math.max(1, ...rows.map((r) => r.length))
      const line = (r: string[]) => `| ${Array.from({ length: width }, (_, k) => r[k] ?? " ").join(" | ")} |`
      const out = [line(rows[0] ?? []), `| ${Array(width).fill("---").join(" | ")} |`, ...rows.slice(1).map(line)]
      state.write(out.join("\n"))
      state.closeBlock(node)
    },
  }
  return w
}
