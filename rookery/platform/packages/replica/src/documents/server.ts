// The live documents' server: one Hocuspocus core, spoken to over the
// replica's pipe session, with whole states kept through magpie.doctable.
//
// A sync stream is a WebSocketLike shim fed Hocuspocus's messages; an edit
// or a read is a direct connection to the same document. Persistence is
// Hocuspocus's Database extension: fetch loads the state and the updates
// after it from Go, and store writes a whole state back with its index.

import { indexOf, schema } from "@aiviarium/magpie-docs"
import { Database } from "@hocuspocus/extension-database"
import { Hocuspocus } from "@hocuspocus/server"
import { yXmlFragmentToProsemirrorJSON } from "y-prosemirror"
import * as Y from "yjs"
import type { Link } from "../link"
import { applyEdits, blocksOf, type Content, convert, type EditOp, type Format, render } from "./edit"
import { contentOf, FRAGMENT, insertBlocks, type PMNode, paragraph, toJSON } from "./json"

/** The table facet Go serves (documents/table.go). */
export const TABLE = "magpie.doctable"

/** Who acts on a document, as the facet carries it. */
export interface Who {
  principal: string
  name: string
}

/** The metadata of a sync stream, as its context. */
export interface SyncContext {
  doc: string
  who: Who
  write: boolean
  /** A direct connection that only reads: its store is skipped. */
  read?: boolean
}

/** What magpie.doctable's load answers. */
interface Loaded {
  state: Uint8Array | null
  pending: Uint8Array[]
}

/** The state a new document starts from, or one empty paragraph. */
export function initialState(blocks: PMNode[]): Uint8Array {
  const d = new Y.Doc()
  try {
    d.clientID = clientIdOf("magpie")
    insertBlocks(d.getXmlFragment(FRAGMENT), 0, blocks.length ? blocks : [paragraph()])
    return Y.encodeStateAsUpdate(d)
  } finally {
    d.destroy()
  }
}

/** The blocks of a saved state. */
export function blocksOfState(state: Uint8Array): PMNode[] {
  const d = new Y.Doc()
  try {
    Y.applyUpdate(d, state)
    return contentOf(toJSON(d.getXmlFragment(FRAGMENT)))
  } finally {
    d.destroy()
  }
}

/** A stable Yjs client ID for an actor's server-side edits. */
export function clientIdOf(principal: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < principal.length; i++) {
    h ^= principal.charCodeAt(i)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return h === 0 ? 1 : h
}

/** The documents' Hocuspocus server. */
export class DocumentsServer {
  readonly hocuspocus: Hocuspocus

  constructor(private readonly link: Link) {
    this.hocuspocus = new Hocuspocus({
      quiet: true,
      extensions: [
        new Database({
          fetch: ({ documentName }) => this.fetch(documentName),
          store: (data) => this.store(data),
        }),
      ],
      onAuthenticate: async ({ documentName, context, connectionConfig }) => {
        const c = context as SyncContext
        if (!c || documentName !== c.doc) throw new Error("not this document")
        connectionConfig.readOnly = !c.write
      },
    })
  }

  private async fetch(documentName: string): Promise<Uint8Array | null> {
    const loaded = (await this.link.call(TABLE, "load", documentName)) as Loaded
    const updates: Uint8Array[] = []
    if (loaded?.state?.length) updates.push(loaded.state)
    for (const u of loaded?.pending ?? []) if (u?.length) updates.push(u)
    return updates.length ? Y.mergeUpdates(updates) : null
  }

  private async store(data: {
    document: Y.Doc
    documentName: string
    state: Uint8Array
    lastContext: unknown
  }): Promise<void> {
    const context = data.lastContext as SyncContext | undefined
    if (context?.read) return
    const json = yXmlFragmentToProsemirrorJSON(data.document.getXmlFragment(FRAGMENT))
    const ix = indexOf(schema.nodeFromJSON(json))
    await this.link.call(TABLE, "store", {
      doc: data.documentName,
      state: data.state,
      by: context?.who?.principal ?? "",
      index: { title: ix.title, text: ix.text, mentions: [...ix.mentions, ...ix.blobs] },
    })
  }

  /** Runs one sync stream: Hocuspocus's messages in, its messages out. */
  async sync(
    doc: string,
    who: Who,
    write: boolean,
    input: AsyncIterable<Uint8Array>,
    send: (b: Uint8Array) => Promise<void>,
  ) {
    let sending: Promise<void> = Promise.resolve()
    const stop = new AbortController()
    const stopped = new Promise<"stop">((resolve) => {
      if (stop.signal.aborted) resolve("stop")
      else stop.signal.addEventListener("abort", () => resolve("stop"), { once: true })
    })
    const shim = {
      readyState: 1,
      send(data: string | ArrayBufferLike | Blob | ArrayBufferView) {
        const bytes = bytesOf(data)
        sending = sending
          .then(() => (stop.signal.aborted ? undefined : send(bytes)))
          .catch(() => stop.abort())
      },
      close() {
        stop.abort()
      },
    }
    const connection = this.hocuspocus.handleConnection(shim as never, new Request(`http://replica/${doc}`), {
      doc,
      who,
      write,
    } satisfies SyncContext)
    const it = input[Symbol.asyncIterator]()
    try {
      for (;;) {
        const next = await Promise.race([it.next(), stopped])
        if (next === "stop" || next.done) break
        connection.handleMessage(next.value)
      }
    } finally {
      await sending
      connection.handleClose({ code: 1000, reason: "the stream ended" })
      void it.return?.()
    }
  }

  /** Reads a document, or a saved state, in a format. */
  async read(doc: string, format: Format, state?: Uint8Array): Promise<{ content: Content; blocks: number }> {
    if (state) {
      const blocks = blocksOfState(state)
      return { content: render(blocks, format), blocks: blocks.length }
    }
    const c = await this.direct(doc, { doc, who: { principal: "", name: "" }, write: false, read: true })
    try {
      const d = connected(c.document)
      const blocks = contentOf(toJSON(d.getXmlFragment(FRAGMENT)))
      return { content: render(blocks, format), blocks: blocks.length }
    } finally {
      await c.disconnect()
    }
  }

  /** Edits a document as who, merged with live edits, and answers its blocks once written. */
  async edit(doc: string, who: Who, ops: EditOp[]): Promise<number> {
    const c = await this.direct(doc, { doc, who, write: true })
    let blocks = 0
    try {
      const d = connected(c.document)
      d.transact(() => applyEdits(d.getXmlFragment(FRAGMENT), ops))
      blocks = d.getXmlFragment(FRAGMENT).length
    } finally {
      // Storing when the direct connection ends is what makes the answer mean "written".
      await c.disconnect()
    }
    return blocks
  }

  /** Makes a saved state the content again. */
  async restore(doc: string, who: Who, state: Uint8Array): Promise<number> {
    const blocks = blocksOfState(state)
    const c = await this.direct(doc, { doc, who, write: true })
    let length = 0
    try {
      const d = connected(c.document)
      d.transact(() => {
        const frag = d.getXmlFragment(FRAGMENT)
        if (frag.length) frag.delete(0, frag.length)
        insertBlocks(frag, 0, blocks.length ? blocks : [paragraph()])
      })
      length = d.getXmlFragment(FRAGMENT).length
    } finally {
      await c.disconnect()
    }
    return length
  }

  /** A document's live state, in Yjs's update format. */
  async state(doc: string): Promise<Uint8Array> {
    const c = await this.direct(doc, { doc, who: { principal: "", name: "" }, write: false, read: true })
    try {
      return Y.encodeStateAsUpdate(connected(c.document))
    } finally {
      await c.disconnect()
    }
  }

  /** A first state for content, or one empty paragraph. */
  initial(content?: Content): Uint8Array {
    return initialState(content ? blocksOf(content) : [])
  }

  /** Content in another format, with no document. */
  convert(content: Content, to: Format): Content {
    return convert(content, to)
  }

  /** Drops a document's live replica, as when it is deleted. */
  async close(doc: string): Promise<void> {
    this.hocuspocus.closeConnections(doc)
    const open = this.hocuspocus.documents?.get(doc)
    if (open) await this.hocuspocus.unloadDocument(open)
  }

  private direct(doc: string, context: SyncContext) {
    return this.hocuspocus.openDirectConnection(doc, context)
  }
}

function connected(doc: Y.Doc | null): Y.Doc {
  if (!doc) throw new Error("the direct connection has no document")
  return doc
}

function bytesOf(data: string | ArrayBufferLike | Blob | ArrayBufferView): Uint8Array {
  if (typeof data === "string") return new TextEncoder().encode(data)
  if (ArrayBuffer.isView(data)) return new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
  if (data instanceof ArrayBuffer) return new Uint8Array(data)
  throw new Error("a Blob is not a Hocuspocus message")
}
