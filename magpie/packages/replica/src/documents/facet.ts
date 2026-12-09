// magpie.replica.documents: what Go's magpie.documents asks of the documents' replica on the pipe session
// (documents/replica.go). Go checks who may do what before it calls; this facet trusts it.
import {
  type CallContext,
  type Facet,
  FacetBuilder,
  field,
  type HandlerMap,
  optionalField,
  SparrowError,
  stream,
  T,
} from "@aiviarium/sparrow"
import type { Link } from "../link"
import { type Content, type EditOp, InvalidContent } from "./edit"
import { DocumentsServer } from "./server"

export const FACET = "magpie.replica.documents"

export function documentsFacet(id: number): Facet {
  const b = new FacetBuilder(FACET, "1.0.0").id(id)
  const read = b.struct("Read", [
    field("doc", T.string),
    field("format", T.string),
    optionalField("state", T.bytes),
  ])
  const rendered = b.struct("Rendered", [field("content", T.string), field("blocks", T.uint)])
  const edit = b.struct("Edit", [
    field("doc", T.string),
    field("who", T.string),
    field("name", T.string),
    field("ops", T.string),
  ])
  const conv = b.struct("Convert", [field("content", T.string), field("to", T.string)])
  const restore = b.struct("Restore", [
    field("doc", T.string),
    field("who", T.string),
    field("name", T.string),
    field("state", T.bytes),
  ])
  const s = b.service("Documents")
  s.method("sync", stream(T.bytes), stream(T.bytes))
  s.method("read", read, rendered)
  s.method("edit", edit, T.uint)
  s.method("convert", conv, T.string)
  s.method("initial", T.string, T.bytes, { idempotent: true })
  s.method("state", T.string, T.bytes, { idempotent: true })
  s.method("restore", restore, T.uint)
  s.method("close", T.string, T.unit)
  return b.build()
}

const HEX = /^[0-9a-f]{32}$/

function docOf(v: unknown): string {
  if (typeof v !== "string" || !HEX.test(v))
    throw new SparrowError("invalid_argument", "a document is named by 32 hex digits")
  return v
}

/** A text metadata value. */
function meta(md: unknown, key: string): string {
  const v = md instanceof Map ? md.get(key) : (md as Record<string, unknown> | undefined)?.[key]
  return typeof v === "string" ? v : ""
}

function parseJSON(s: string, what: string): unknown {
  try {
    return JSON.parse(s)
  } catch {
    throw new SparrowError("invalid_argument", `${what} is not JSON`)
  }
}

function format(v: unknown): "markdown" | "prosemirror" | "text" {
  if (v === "markdown" || v === "prosemirror" || v === "text") return v
  throw new SparrowError(
    "invalid_argument",
    `a format is markdown, prosemirror or text, not ${JSON.stringify(v)}`,
  )
}

function contentText(c: Content): string {
  if ("markdown" in c) return c.markdown
  if ("text" in c) return c.text
  return JSON.stringify(c.prosemirror)
}

/** Answers the caller's mistakes with invalid_argument. */
async function guard<X>(f: () => X | Promise<X>): Promise<X> {
  try {
    return await f()
  } catch (e) {
    if (e instanceof InvalidContent) throw new SparrowError("invalid_argument", e.message)
    throw e
  }
}

export function documentsHandlers(
  link: Link,
  _tuning?: unknown,
): { handlers: HandlerMap; documents: DocumentsServer } {
  const documents = new DocumentsServer(link)

  const handlers: HandlerMap = {
    [FACET]: {
      sync: (input: AsyncIterable<Uint8Array>, ctx: CallContext) => {
        const doc = docOf(meta(ctx.metadata, "doc"))
        const who = { principal: meta(ctx.metadata, "who"), name: meta(ctx.metadata, "name") }
        return documents.sync(doc, who, meta(ctx.metadata, "write") === "1", input, (b) => ctx.send(b))
      },
      read: (i: { doc: string; format: string; state?: Uint8Array }) =>
        guard(async () => {
          const { content, blocks } = await documents.read(docOf(i.doc), format(i.format), i.state)
          return { content: contentText(content), blocks }
        }),
      edit: (i: { doc: string; who: string; name: string; ops: string }) =>
        guard(async () => {
          const ops = parseJSON(i.ops, "ops") as EditOp[]
          if (!Array.isArray(ops)) throw new InvalidContent("ops is a list")
          return documents.edit(docOf(i.doc), { principal: i.who, name: i.name }, ops)
        }),
      convert: (i: { content: string; to: string }) =>
        guard(() =>
          JSON.stringify(documents.convert(parseJSON(i.content, "content") as Content, format(i.to))),
        ),
      initial: (s: string) =>
        guard(() => documents.initial(s ? (parseJSON(s, "content") as Content) : undefined)),
      state: async (hex: string) => documents.state(docOf(hex)),
      restore: (i: { doc: string; who: string; name: string; state: Uint8Array }) =>
        guard(async () => documents.restore(docOf(i.doc), { principal: i.who, name: i.name }, i.state)),
      close: async (hex: string) => {
        await documents.close(docOf(hex))
        return null
      },
    },
  }
  return { handlers, documents }
}
