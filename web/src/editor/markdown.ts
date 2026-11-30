// Markdown in and out of a formatting schema: CommonMark with strikethrough, and no HTML, so pasted or stored
// text can't bring markup the field doesn't draw. A mention is a link to an entity URI, [Ada](user://…), as the
// documents write it (host/src/documents/markdown.ts).

import MarkdownIt, { type Token } from "markdown-it"
import { defaultMarkdownSerializer, MarkdownParser, MarkdownSerializer } from "prosemirror-markdown"
import type { Node, Schema } from "prosemirror-model"
import { blockRules, blockTokens, blockWriters } from "./markdown-blocks"
import { entityUri, safeHref, safeImageSrc } from "./schema"

function markdownIt(mentions: boolean, blocks: boolean) {
  const md = new MarkdownIt("commonmark", { html: false }).enable("strikethrough")
  md.validateLink = (url) => safeHref(url) || (mentions && entityUri(url)) || (blocks && safeImageSrc(url))
  if (blocks) {
    md.enable("table")
    blockRules(md)
  }
  // Without image blocks, an image is kept as its text.
  else
    md.core.ruler.push("image_text", (state) => {
      for (const b of state.tokens)
        for (const c of b.children ?? [])
          if (c.type === "image") {
            c.type = "text"
            c.content = (c.children ?? []).map((k) => k.content).join("")
          }
    })
  if (mentions)
    md.core.ruler.push("mentions", (state) => {
      for (const block of state.tokens) if (block.children) block.children = mentionTokens(block.children, state.Token)
    })
  return md
}

/** Folds each link to an entity URI, with its text, into one mention token. */
function mentionTokens(children: Token[], Tok: typeof Token): Token[] {
  const out: Token[] = []
  for (let i = 0; i < children.length; i++) {
    const t = children[i]!
    const href = t.type === "link_open" ? String(t.attrGet("href") ?? "") : ""
    if (!entityUri(href)) {
      out.push(t)
      continue
    }
    let label = ""
    let j = i + 1
    for (; j < children.length && children[j]!.type !== "link_close"; j++) label += children[j]!.content
    const m = new Tok("mention", "", 0)
    m.attrSet("href", href)
    m.content = label.replace(/^@/, "")
    out.push(m)
    i = j
  }
  return out
}

type Md = ReturnType<typeof markdownIt>
const instances = new Map<string, Md>()
function mdFor(mentions: boolean, blocks: boolean): Md {
  const k = `${mentions}${blocks}`
  let md = instances.get(k)
  if (!md) {
    md = markdownIt(mentions, blocks)
    instances.set(k, md)
  }
  return md
}

/** A list is tight when its paragraphs are hidden, as markdown-it marks them in a list without blank lines. */
function tight(t: { type: string; hidden?: boolean }[], i: number) {
  while (++i < t.length) if (t[i]!.type !== "list_item_open") return { tight: !!t[i]!.hidden }
  return { tight: false }
}

const parsers = new WeakMap<Schema, MarkdownParser>()

function parser(schema: Schema): MarkdownParser {
  let p = parsers.get(schema)
  if (!p) {
    const mentions = !!schema.nodes.mention
    const blocks = !!schema.nodes.table
    p = new MarkdownParser(schema, mdFor(mentions, blocks), {
      blockquote: { block: "blockquote" },
      paragraph: { block: "paragraph" },
      list_item: { block: "list_item" },
      bullet_list: { block: "bullet_list", getAttrs: (_, t, i) => tight(t, i) },
      ordered_list: {
        block: "ordered_list",
        getAttrs: (tok, t, i) => ({ order: Number(tok.attrGet("start")) || 1, ...tight(t, i) }),
      },
      heading: { block: "heading", getAttrs: (tok) => ({ level: Math.min(3, Number(tok.tag.slice(1))) }) },
      code_block: { block: "code_block", noCloseToken: true },
      fence: { block: "code_block", getAttrs: (tok) => ({ language: tok.info || "" }), noCloseToken: true },
      hr: { node: "horizontal_rule" },
      hardbreak: { node: "hard_break" },
      em: { mark: "em" },
      strong: { mark: "strong" },
      s: { mark: "strike" },
      link: { mark: "link", getAttrs: (tok) => ({ href: tok.attrGet("href"), title: tok.attrGet("title") || null }) },
      code_inline: { mark: "code", noCloseToken: true },
      ...(blocks ? blockTokens : {}),
      ...(mentions
        ? {
            mention: {
              node: "mention",
              getAttrs: (tok) => ({ uri: tok.attrGet("href"), label: tok.content }),
              noCloseToken: true,
            },
          }
        : {}),
    })
    parsers.set(schema, p)
  }
  return p
}

/** The document for this Markdown, in a schema with formatting. */
export function parseMarkdown(schema: Schema, text: string): Node {
  return parser(schema).parse(text)
}

const serializer: MarkdownSerializer = new MarkdownSerializer(
  {
    ...defaultMarkdownSerializer.nodes,
    bullet_list(state, node) {
      state.renderList(node, "  ", () => "- ")
    },
    code_block(state, node) {
      const ticks = node.textContent.match(/`{3,}/gm)
      const fence = ticks ? `${ticks.sort().slice(-1)[0]}\`` : "```"
      state.write(`${fence}${node.attrs.language || ""}\n`)
      state.text(node.textContent, false)
      state.write("\n")
      state.write(fence)
      state.closeBlock(node)
    },
    mention(state, node) {
      state.write(`[${state.esc(node.attrs.label || node.attrs.uri)}](${node.attrs.uri})`)
    },
    ...blockWriters(() => serializer),
  },
  {
    ...defaultMarkdownSerializer.marks,
    strike: { open: "~~", close: "~~", mixable: true, expelEnclosingWhitespace: true },
  },
)

/** The Markdown for a document. */
export function toMarkdown(doc: Node): string {
  return serializer.serialize(doc, { tightLists: true })
}
