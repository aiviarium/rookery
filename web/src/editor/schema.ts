// The editor's document schema, built from the features a field turns on: a plain field has paragraphs and line
// breaks only, so pasted formatting it can't hold is dropped rather than kept out of sight.

import { type MarkSpec, type NodeSpec, Schema } from "prosemirror-model"

/** What a field holds beyond plain text. */
export interface SchemaFeatures {
  /** Headings, quotes, lists, code blocks, rules, and bold, italic, strike, code and links. */
  formatting?: boolean
}

const base: Record<string, NodeSpec> = {
  doc: { content: "block+" },
  paragraph: {
    content: "inline*",
    group: "block",
    parseDOM: [{ tag: "p" }],
    toDOM: () => ["p", 0],
  },
  text: { group: "inline" },
  hard_break: {
    inline: true,
    group: "inline",
    selectable: false,
    parseDOM: [{ tag: "br" }],
    toDOM: () => ["br"],
  },
}

const blocks: Record<string, NodeSpec> = {
  heading: {
    attrs: { level: { default: 1, validate: "number" } },
    content: "inline*",
    group: "block",
    defining: true,
    parseDOM: [
      { tag: "h1", attrs: { level: 1 } },
      { tag: "h2", attrs: { level: 2 } },
      { tag: "h3", attrs: { level: 3 } },
      // Smaller headings than the field draws become its smallest.
      { tag: "h4", attrs: { level: 3 } },
      { tag: "h5", attrs: { level: 3 } },
      { tag: "h6", attrs: { level: 3 } },
    ],
    toDOM: (n) => [`h${n.attrs.level}`, 0],
  },
  blockquote: {
    content: "block+",
    group: "block",
    defining: true,
    parseDOM: [{ tag: "blockquote" }],
    toDOM: () => ["blockquote", 0],
  },
  code_block: {
    content: "text*",
    marks: "",
    group: "block",
    code: true,
    defining: true,
    attrs: { params: { default: "", validate: "string" } },
    parseDOM: [{ tag: "pre", preserveWhitespace: "full" }],
    toDOM: () => ["pre", ["code", 0]],
  },
  horizontal_rule: {
    group: "block",
    parseDOM: [{ tag: "hr" }],
    toDOM: () => ["hr"],
  },
  bullet_list: {
    content: "list_item+",
    group: "block",
    attrs: { tight: { default: true } },
    parseDOM: [{ tag: "ul" }],
    toDOM: () => ["ul", 0],
  },
  ordered_list: {
    content: "list_item+",
    group: "block",
    attrs: { order: { default: 1, validate: "number" }, tight: { default: true } },
    parseDOM: [{ tag: "ol", getAttrs: (d) => ({ order: Number((d as HTMLElement).getAttribute("start") ?? 1) || 1 }) }],
    toDOM: (n) => (n.attrs.order === 1 ? ["ol", 0] : ["ol", { start: n.attrs.order }, 0]),
  },
  list_item: {
    content: "paragraph block*",
    defining: true,
    parseDOM: [{ tag: "li" }],
    toDOM: () => ["li", 0],
  },
}

/** Whether a link may be followed: web and mail addresses and relative ones, never script. */
export function safeHref(href: string): boolean {
  const h = href.trim()
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(h)
  return !scheme || ["http", "https", "mailto"].includes(scheme[1]!.toLowerCase())
}

const marks: Record<string, MarkSpec> = {
  link: {
    attrs: { href: { validate: "string" }, title: { default: null } },
    inclusive: false,
    parseDOM: [
      {
        tag: "a[href]",
        getAttrs: (d) => {
          const href = (d as HTMLElement).getAttribute("href") ?? ""
          return safeHref(href) ? { href, title: (d as HTMLElement).getAttribute("title") } : false
        },
      },
    ],
    toDOM: (m) => [
      "a",
      { href: safeHref(m.attrs.href) ? m.attrs.href : "#", title: m.attrs.title, rel: "noopener noreferrer" },
      0,
    ],
  },
  em: {
    parseDOM: [
      { tag: "i" },
      { tag: "em" },
      { style: "font-style=italic" },
      { style: "font-style=normal", clearMark: (m) => m.type.name === "em" },
    ],
    toDOM: () => ["em", 0],
  },
  strong: {
    parseDOM: [
      { tag: "strong" },
      // Google Docs wraps everything in <b style="font-weight: normal">.
      { tag: "b", getAttrs: (d) => (d as HTMLElement).style.fontWeight !== "normal" && null },
      { style: "font-weight=400", clearMark: (m) => m.type.name === "strong" },
      { style: "font-weight", getAttrs: (v) => /^(bold(er)?|[5-9]\d{2,})$/.test(v as string) && null },
    ],
    toDOM: () => ["strong", 0],
  },
  strike: {
    parseDOM: [{ tag: "s" }, { tag: "del" }, { tag: "strike" }, { style: "text-decoration=line-through" }],
    toDOM: () => ["s", 0],
  },
  code: {
    excludes: "_",
    code: true,
    parseDOM: [{ tag: "code" }],
    toDOM: () => ["code", 0],
  },
}

/** The schema for these features. */
export function buildSchema(f: SchemaFeatures = {}): Schema {
  if (!f.formatting) return new Schema({ nodes: base })
  // paragraph stays first: it is the default block.
  const { doc, paragraph, text, hard_break } = base
  return new Schema({ nodes: { doc: doc!, paragraph: paragraph!, ...blocks, text: text!, hard_break: hard_break! }, marks })
}
