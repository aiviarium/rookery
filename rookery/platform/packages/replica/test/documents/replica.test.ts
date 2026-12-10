// The Hocuspocus server at the heart of the replica: states and pending
// updates from magpie.doctable, a sync stream over the shim, read-only
// connections, and stores with the index.
import { describe, expect, test } from "bun:test"
import { contentOf, parseMarkdown, plainText, schema } from "@aiviarium/magpie-docs"
import * as encoding from "lib0/encoding"
import * as Y from "yjs"
import { insertBlocks, toJSON } from "../../src/documents/json"
import { DocumentsServer, type SyncContext } from "../../src/documents/server"
import type { Link } from "../../src/link"

const HEX = "0123456789abcdef0123456789abcdef"

interface Stored {
  state: Uint8Array | null
  pending: Uint8Array[]
}

class FakeLink implements Link {
  readonly stopping = new AbortController().signal
  readonly loads = new Map<string, Stored>()
  readonly stores: {
    doc: string
    state: Uint8Array
    by: string
    index: { title: string; text: string; mentions: string[] }
  }[] = []

  async call(_facet: string, method: string, input?: unknown) {
    if (method === "load") return this.loads.get(input as string) ?? { state: null, pending: [] }
    if (method === "store") {
      const s = input as (typeof this.stores)[number]
      this.stores.push(s)
      this.loads.set(s.doc, { state: s.state, pending: [] })
      return null
    }
    if (method === "lastVersionAt") return 0
    return null
  }

  stream(): never {
    throw new Error("no streams here")
  }

  session(): never {
    throw new Error("no session here")
  }

  log() {}
}

function bytes(data: string | ArrayBufferLike | Blob | ArrayBufferView): Uint8Array {
  if (typeof data === "string") return new TextEncoder().encode(data)
  if (ArrayBuffer.isView(data)) return new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
  return new Uint8Array(data as ArrayBuffer)
}

function authMessage(doc: string): Uint8Array {
  const e = encoding.createEncoder()
  encoding.writeVarString(e, doc)
  encoding.writeVarUint(e, 2) // MessageType.Auth
  encoding.writeVarUint(e, 0) // AuthMessageType.Token
  encoding.writeVarString(e, "")
  return encoding.toUint8Array(e)
}

function updateMessage(doc: string, update: Uint8Array): Uint8Array {
  const e = encoding.createEncoder()
  encoding.writeVarString(e, doc)
  encoding.writeVarUint(e, 0) // MessageType.Sync
  encoding.writeVarUint(e, 2) // messageYjsUpdate
  encoding.writeVarUint8Array(e, update)
  return encoding.toUint8Array(e)
}

class Client {
  readonly fromServer: Uint8Array[] = []
  private readonly stop = new AbortController()
  readonly connection: ReturnType<DocumentsServer["hocuspocus"]["handleConnection"]>

  constructor(server: DocumentsServer, doc: string, write: boolean) {
    const shim = {
      readyState: 1,
      send: (data: string | ArrayBufferLike | Blob | ArrayBufferView) => {
        this.fromServer.push(bytes(data))
      },
      close: () => this.stop.abort(),
    }
    this.connection = server.hocuspocus.handleConnection(
      shim as never,
      new Request(`http://replica/${doc}`),
      { doc, who: { principal: "user:ada", name: "Ada" }, write } satisfies SyncContext,
    )
    this.connection.handleMessage(authMessage(doc))
  }

  send(update: Uint8Array) {
    this.connection.handleMessage(updateMessage(HEX, update))
  }

  close() {
    this.connection.handleClose({ code: 1000, reason: "test" })
  }
}

function updateOf(md: string): Uint8Array {
  const d = new Y.Doc()
  insertBlocks(d.getXmlFragment("prosemirror"), 0, contentOf(parseMarkdown(md).toJSON()))
  const update = Y.encodeStateAsUpdate(d)
  d.destroy()
  return update
}

function changed(server: DocumentsServer): Promise<void> {
  return new Promise<void>((resolve) => server.hocuspocus.configure({ onChange: async () => resolve() }))
}

async function textOf(server: DocumentsServer, doc: string): Promise<string> {
  const c = await server.hocuspocus.openDirectConnection(doc, { doc, read: true })
  try {
    const d = c.document
    if (!d) throw new Error("no document")
    return plainText(schema.nodeFromJSON(toJSON(d.getXmlFragment("prosemirror"))))
  } finally {
    await c.disconnect()
  }
}

describe("server", () => {
  test("fetch merges the state and the pending updates", async () => {
    const link = new FakeLink()
    link.loads.set(HEX, {
      state: updateOf("# Kept"),
      pending: [updateOf("Pending")],
    })
    const server = new DocumentsServer(link)
    const { content } = await server.read(HEX, "text")
    const text = "text" in content ? content.text : ""
    expect(text).toContain("Kept")
    expect(text).toContain("Pending")
  })

  test("two connections converge", async () => {
    const link = new FakeLink()
    const server = new DocumentsServer(link)
    const a = new Client(server, HEX, true)
    const b = new Client(server, HEX, true)
    const first = changed(server)
    a.send(updateOf("From A"))
    await first
    const second = changed(server)
    b.send(updateOf("From B"))
    await second
    const merged = await textOf(server, HEX)
    expect(merged).toContain("From A")
    expect(merged).toContain("From B")
    a.close()
    b.close()
    await server.close(HEX)
  })

  test("a read-only connection's update is refused", async () => {
    const link = new FakeLink()
    const server = new DocumentsServer(link)
    const viewer = new Client(server, HEX, false)
    viewer.send(updateOf("Not mine"))
    expect(await textOf(server, HEX)).toBe("")
    viewer.close()
    await server.close(HEX)
  })

  test("a server-side edit stores the state with its index", async () => {
    const link = new FakeLink()
    const server = new DocumentsServer(link)
    const blocks = await server.edit(HEX, { principal: "user:ada", name: "Ada" }, [
      { replace: { markdown: "# Title\n\nBody" } },
    ])
    expect(blocks).toBeGreaterThan(0)
    expect(link.stores).toHaveLength(1)
    expect(link.stores[0]?.index.title).toBe("Title")
    expect(link.stores[0]?.by).toBe("user:ada")
    expect(link.stores[0]?.index.text).toContain("Body")
    await server.close(HEX)
  })

  test("a saved state reads and restores", async () => {
    const link = new FakeLink()
    const server = new DocumentsServer(link)
    const state = server.initial({ markdown: "# Old" })
    const { blocks } = await server.read(HEX, "markdown", state)
    expect(blocks).toBe(1)
    await server.edit(HEX, { principal: "user:ada", name: "Ada" }, [{ replace: { text: "new" } }])
    await server.restore(HEX, { principal: "user:ada", name: "Ada" }, state)
    const { content } = await server.read(HEX, "markdown")
    expect(content).toEqual({ markdown: "# Old" })
    await server.close(HEX)
  })
})
