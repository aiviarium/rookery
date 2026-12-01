// The console's side of language servers: LSP frames in a byte stream, the channel over a call, which server and
// workspace a file gets, and one server shared by the editors of a workspace. The editor on the other end of the
// channel is in e2e/code.ts, and a real gopls through rookeryd in e2e/console.ts.

import { expect, describe as group, test } from "bun:test"
import type { LspServer } from "../src/api"
import type { LanguageServer } from "../src/code/api"
import { FrameReader, frame, lspChannel, serverFor, shareServer, workspaceOf } from "../src/lsp"
import type { Call } from "../src/rpc"

const enc = new TextEncoder()
const dec = new TextDecoder()

group("frames", () => {
  test("a frame carries its length in bytes", () => {
    const f = frame('{"a":"é"}')
    expect(dec.decode(f)).toBe('Content-Length: 10\r\n\r\n{"a":"é"}')
  })

  test("pieces of any size make whole messages", () => {
    const a = '{"id":1}'
    const b = '{"id":"é-two"}'
    const all = new Uint8Array([...frame(a), ...frame(b)])
    const r = new FrameReader()
    const got: string[] = []
    for (let i = 0; i < all.length; i += 3) got.push(...r.push(all.subarray(i, i + 3)))
    expect(got).toEqual([a, b])
    // Both at once.
    expect(new FrameReader().push(all)).toEqual([a, b])
  })

  test("a frame without a length is an error", () => {
    expect(() => new FrameReader().push(enc.encode("Content-Type: x\r\n\r\n{}"))).toThrow()
  })
})

/** A call whose server output is whatever the test pushes, and that keeps what is sent to it. */
function fakeCall() {
  const sent: string[] = []
  let canceled = false
  const queue: (Uint8Array | Error | null)[] = []
  let wake: () => void = () => {}
  const push = (b: Uint8Array) => {
    queue.push(b)
    wake()
  }
  const finish = (e?: Error) => {
    queue.push(e ?? null)
    wake()
  }
  const call = {
    async *byteChunks() {
      for (;;) {
        while (queue.length === 0) await new Promise<void>((r) => (wake = r))
        const x = queue.shift()!
        if (x === null) return
        if (x instanceof Error) throw x
        yield x
      }
    },
    async sendBytes(_t: number, d: Uint8Array, fin?: boolean) {
      expect(fin).toBe(false)
      sent.push(dec.decode(d))
    },
    cancel: () => {
      canceled = true
      finish()
    },
    result: async () => null,
    bytes: async () => new Uint8Array(),
    [Symbol.asyncIterator]: async function* () {},
  } as unknown as Call
  return { call, sent, push, finish, canceled: () => canceled }
}

const tick = () => new Promise((r) => setTimeout(r, 5))

group("lspChannel", () => {
  test("messages from the server arrive one by one, even before anyone listens", async () => {
    const f = fakeCall()
    const ch = lspChannel(f.call)
    f.push(frame('{"early":1}'))
    await tick()
    const got: string[] = []
    ch.onMessage((m) => got.push(m))
    f.push(frame('{"late":2}'))
    await tick()
    expect(got).toEqual(['{"early":1}', '{"late":2}'])
  })

  test("what is sent goes as frames, in order, and never ends the stream", async () => {
    const f = fakeCall()
    const ch = lspChannel(f.call)
    ch.send('{"n":1}')
    ch.send('{"n":2}')
    await tick()
    expect(f.sent).toEqual([dec.decode(frame('{"n":1}')), dec.decode(frame('{"n":2}'))])
  })

  test("the server ending, or an error, closes the channel; dispose cancels the call", async () => {
    const a = fakeCall()
    const ca = lspChannel(a.call)
    let closed: number | undefined
    ca.onClose((code) => (closed = code))
    a.finish()
    await tick()
    expect(closed).toBe(1000)

    const b = fakeCall()
    const cb = lspChannel(b.call)
    let reason: unknown
    let code: number | undefined
    cb.onError((r) => (reason = r))
    cb.onClose((c) => (code = c))
    b.finish(new Error("the host went away"))
    await tick()
    expect(String(reason)).toContain("the host went away")
    expect(code).toBe(1011)

    const c = fakeCall()
    lspChannel(c.call).dispose()
    expect(c.canceled()).toBe(true)
  })
})

const server = (over: Partial<LspServer>): LspServer => ({
  name: "gopls",
  languages: ["go"],
  extensions: [".go"],
  rootMarkers: ["go.mod"],
  source: "builtin",
  available: true,
  ...over,
})

group("which server, which workspace", () => {
  const servers = [
    server({}),
    server({ name: "rust-analyzer", languages: ["rust"], extensions: [".rs"], rootMarkers: ["Cargo.toml"], available: false }),
    server({ name: "tsls", languages: ["typescript"], extensions: [".ts", ".tsx"], rootMarkers: ["package.json"] }),
  ]

  test("a file gets the installed server for its extension", () => {
    expect(serverFor(servers, "/srv/app/main.go")?.name).toBe("gopls")
    expect(serverFor(servers, "/srv/app/App.TSX")?.name).toBe("tsls")
    expect(serverFor(servers, "/srv/lib.rs")).toBeUndefined() // not installed
    expect(serverFor(servers, "/srv/README")).toBeUndefined()
    expect(serverFor(servers, "/srv/.go")).toBeUndefined() // a dotfile has no extension
  })

  test("the workspace is the nearest folder above the file with a root marker", async () => {
    const files = new Set(["/srv/app/go.mod", "/srv/other/go.mod"])
    const host = { stat: async (p: string) => (files.has(p) ? ({ path: p } as never) : null) }
    expect(await workspaceOf(host, servers[0]!, "/srv/app/cmd/tool/main.go")).toBe("/srv/app")
    expect(await workspaceOf(host, servers[0]!, "/srv/app/main.go")).toBe("/srv/app")
    // No marker anywhere: the file's own folder.
    expect(await workspaceOf(host, servers[0]!, "/tmp/x/y/main.go")).toBe("/tmp/x/y")
    // A host that errors on stat has no marker there.
    expect(await workspaceOf({ stat: async () => Promise.reject(new Error("no")) }, servers[0]!, "/a/b.go")).toBe("/a")
  })
})

group("shared servers", () => {
  test("one server for the editors of a workspace, stopped with the last", async () => {
    let started = 0
    let stopped = 0
    const start = async (): Promise<LanguageServer> => {
      started++
      return { closed: new Promise(() => {}), dispose: async () => void stopped++ }
    }
    const a = await shareServer("h|gopls|/srv/app", start)
    const b = await shareServer("h|gopls|/srv/app", start)
    const other = await shareServer("h|gopls|/srv/other", start)
    expect(started).toBe(2)
    a()
    a() // a second release is no release
    await tick()
    expect(stopped).toBe(0)
    b()
    await tick()
    expect(stopped).toBe(1)
    other()
    await tick()
    expect(stopped).toBe(2)
    // After the last release the next editor starts it again.
    const again = await shareServer("h|gopls|/srv/app", start)
    expect(started).toBe(3)
    again()
  })

  test("state reaches every editor, and one that comes late hears the last", async () => {
    let emit: (s: "ready" | "reconnecting" | "stopped") => void = () => {}
    const start = async (e: typeof emit): Promise<LanguageServer> => {
      emit = e
      return { closed: new Promise(() => {}), dispose: async () => {} }
    }
    const one: string[] = []
    const two: string[] = []
    const a = await shareServer("k", start, (s) => one.push(s))
    emit("ready")
    emit("reconnecting")
    const b = await shareServer("k", start, (s) => two.push(s))
    emit("ready")
    expect(one).toEqual(["ready", "reconnecting", "ready"])
    expect(two).toEqual(["reconnecting", "ready"])
    a()
    b()
  })

  test("a server that fails to start is forgotten, so the next editor tries again", async () => {
    let n = 0
    const start = async (): Promise<LanguageServer> => {
      if (++n === 1) throw new Error("not installed")
      return { closed: new Promise(() => {}), dispose: async () => {} }
    }
    await expect(shareServer("f", start)).rejects.toThrow("not installed")
    const r = await shareServer("f", start)
    expect(n).toBe(2)
    r()
  })
})
