// The documents facet's handlers called directly: the state they keep and the streams they end.
import { describe, expect, test } from "bun:test"
import { parseMarkdown } from "@aiviarium/magpie-docs"
import { documentsHandlers, FACET } from "../../src/documents/facet"
import { contentOf } from "../../src/documents/json"
import { blocksOfState, initialState } from "../../src/documents/server"
import type { Link } from "../../src/link"

const HEX = "0123456789abcdef0123456789abcdef"

function link(state: Uint8Array | null): Link {
  return {
    async call(_facet, method) {
      if (method === "load") return { state, pending: [] }
      if (method === "lastVersionAt") return 0
      return null
    },
    stream() {
      throw new Error("no stream")
    },
    session: () => {
      throw new Error("no session")
    },
    stopping: new AbortController().signal,
    log: () => {},
  }
}

type Handlers = Record<string, Record<string, (i: never, c?: never) => Promise<unknown>>>

const handlersOf = (l: Link) => documentsHandlers(l).handlers as unknown as Handlers

const context = (doc = HEX) =>
  ({
    signal: new AbortController().signal,
    metadata: { doc, who: "user:a", name: "A", write: "1" },
    send: async () => {},
  }) as never

describe("documents", () => {
  test("initial makes a state with one paragraph", async () => {
    const h = handlersOf(link(null))
    const state = await (h[FACET]!.initial as unknown as (s: string) => Promise<Uint8Array>)("")
    expect(blocksOfState(state)).toEqual([{ type: "paragraph" }])
  })

  test("read renders the loaded state", async () => {
    const state = initialState(contentOf(parseMarkdown("# Hello\n\nBody").toJSON()))
    const h = handlersOf(link(state))
    const out = (await (
      h[FACET]!.read as unknown as (i: { doc: string; format: string }) => Promise<{
        content: string
        blocks: number
      }>
    )({ doc: HEX, format: "markdown" })) as { content: string; blocks: number }
    expect(out.content).toContain("# Hello")
    expect(out.blocks).toBe(2)
  })

  test("convert has no document", async () => {
    const h = handlersOf(link(null))
    const out = await (
      h[FACET]!.convert as unknown as (i: { content: string; to: string }) => Promise<string>
    )({
      content: JSON.stringify({ markdown: "# A" }),
      to: "text",
    })
    expect(JSON.parse(out)).toEqual({ text: "A" })
  })

  test("a sync stream that ends returns", async () => {
    const state = initialState([])
    const h = handlersOf(link(state))
    const sync = h[FACET]!.sync as unknown as (input: AsyncIterable<Uint8Array>, ctx: never) => Promise<void>
    await sync(
      (async function* () {
        yield* []
      })(),
      context(),
    )
  })
})
