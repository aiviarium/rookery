// Markdown for the documents' schema: CommonMark with strikethrough and no HTML, so text can't bring markup the
// field doesn't draw. A mention is a link to an entity URI, as the documents write it.

import MarkdownIt, { type Token } from "markdown-it"
import { defaultMarkdownSerializer, MarkdownParser, MarkdownSerializer } from "prosemirror-markdown"
import type { Node } from "prosemirror-model"
import { type BlockMarkdown, blockRules, blockTokens, blockWriters } from "./blocks"
import { entityUri, safeHref, safeImageSrc, schema } from "./schema"

function markdownIt() {
  const md = new MarkdownIt("commonmark", { html: false }).enable("strikethrough")
  md.inline.ruler.before("emphasis", "underline", underline)
  md.validateLink = (url) => safeHref(url) || entityUri(url) || safeImageSrc(url)
  md.enable("table")
  blockRules(md)
  md.core.ruler.push("mentions", (state) => {
    for (const block of state.tokens)
      if (block.children) block.children = mentionTokens(block.children, state.Token)
  })
  return md
}

/**
 * Underline, which Markdown lacks, is the one HTML tag read: <u> with its </u> later in the same text, as the hub's
 * documents write it.
 */
function underline(
  state: InstanceType<typeof MarkdownIt>["inline"]["State"]["prototype"],
  silent: boolean,
): boolean {
  const src = state.src
  const at = state.pos
  const close = src.startsWith("</u>", at)
  if (!close && !src.startsWith("<u>", at)) return false
  let open = 0
  for (const t of state.tokens) open += t.type === "u_open" ? 1 : t.type === "u_close" ? -1 : 0
  if (close ? open === 0 : src.indexOf("</u>", at + 3) < 0) return false
  if (!silent) state.push(close ? "u_close" : "u_open", "u", close ? -1 : 1)
  state.pos += close ? 4 : 3
  return true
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

/**
 * A list is tight when its paragraphs are hidden, as markdown-it marks them in a list without blank lines.
 */
function tight(t: { type: string; hidden?: boolean }[], i: number) {
  while (++i < t.length) if (t[i]!.type !== "list_item_open") return { tight: !!t[i]!.hidden }
  return { tight: false }
}

const parser = new MarkdownParser(schema, markdownIt(), {
  blockquote: { block: "blockquote" },
  paragraph: { block: "paragraph" },
  list_item: { block: "list_item" },
  bullet_list: { block: "bullet_list", getAttrs: (_, t, i) => tight(t, i) },
  ordered_list: {
    block: "ordered_list",
    getAttrs: (tok, t, i) => ({ order: Number(tok.attrGet("start")) || 1, ...tight(t, i) }),
  },
  heading: { block: "heading", getAttrs: (tok) => ({ level: Number(tok.tag.slice(1)) }) },
  code_block: { block: "code_block", noCloseToken: true },
  fence: { block: "code_block", getAttrs: (tok) => ({ language: tok.info || "" }), noCloseToken: true },
  hr: { node: "horizontal_rule" },
  hardbreak: { node: "hard_break" },
  em: { mark: "em" },
  strong: { mark: "strong" },
  s: { mark: "strike" },
  u: { mark: "underline" },
  link: {
    mark: "link",
    getAttrs: (tok) => ({ href: tok.attrGet("href"), title: tok.attrGet("title") || null }),
  },
  code_inline: { mark: "code", noCloseToken: true },
  ...blockTokens,
  mention: {
    node: "mention",
    getAttrs: (tok) => ({ uri: tok.attrGet("href"), label: tok.content }),
    noCloseToken: true,
  },
})

/** The document for this Markdown. */
export function parseMarkdown(text: string): Node {
  return parser.parse(text)
}

/** What a serialisation may add: the Markdown of a plugin block, by its type and attributes. */
export interface ToMarkdownOptions {
  block?: BlockMarkdown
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
    // As the documents write it; Markdown without HTML reads it back as text.
    underline: { open: "<u>", close: "</u>", mixable: true, expelEnclosingWhitespace: true },
  },
)

/** The Markdown for a document. */
export function toMarkdown(doc: Node, opts: ToMarkdownOptions = {}): string {
  // A plugin block's Markdown is the caller's: a serializer is built once, so the hook is set for this call.
  serializer.nodes.plugin_block = blockWriter(opts.block)
  return serializer.serialize(doc, { tightLists: true })
}

function blockWriter(plugin?: BlockMarkdown) {
  const writers = blockWriters(() => serializer, plugin)
  return writers.plugin_block!
}
