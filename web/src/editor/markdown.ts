// Markdown in and out of a formatting schema: CommonMark with strikethrough, and no HTML, so pasted or stored
// text can't bring markup the field doesn't draw.

import MarkdownIt from "markdown-it"
import { defaultMarkdownSerializer, MarkdownParser, MarkdownSerializer } from "prosemirror-markdown"
import type { Node, Schema } from "prosemirror-model"
import { safeHref } from "./schema"

const md = new MarkdownIt("commonmark", { html: false }).enable("strikethrough")
md.validateLink = safeHref

/** A list is tight when its paragraphs are hidden, as markdown-it marks them in a list without blank lines. */
function tight(t: { type: string; hidden?: boolean }[], i: number) {
  while (++i < t.length) if (t[i]!.type !== "list_item_open") return { tight: !!t[i]!.hidden }
  return { tight: false }
}

const parsers = new WeakMap<Schema, MarkdownParser>()

function parser(schema: Schema): MarkdownParser {
  let p = parsers.get(schema)
  if (!p) {
    p = new MarkdownParser(schema, md, {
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
      fence: { block: "code_block", getAttrs: (tok) => ({ params: tok.info || "" }), noCloseToken: true },
      hr: { node: "horizontal_rule" },
      // The field has no images: an image is kept as its text.
      image: { ignore: true, noCloseToken: true },
      hardbreak: { node: "hard_break" },
      em: { mark: "em" },
      strong: { mark: "strong" },
      s: { mark: "strike" },
      link: { mark: "link", getAttrs: (tok) => ({ href: tok.attrGet("href"), title: tok.attrGet("title") || null }) },
      code_inline: { mark: "code", noCloseToken: true },
    })
    parsers.set(schema, p)
  }
  return p
}

/** The document for this Markdown, in a schema with formatting. */
export function parseMarkdown(schema: Schema, text: string): Node {
  return parser(schema).parse(text)
}

const serializer = new MarkdownSerializer(
  {
    ...defaultMarkdownSerializer.nodes,
    bullet_list(state, node) {
      state.renderList(node, "  ", () => "- ")
    },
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
