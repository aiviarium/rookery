// Language servers on a host, for the editor: Lsp.connect relays a server's stdio, which carries LSP frames
// (Content-Length headers), as byte streams; lspChannel turns that into the code module's LspChannel, one JSON-RPC
// message per call of onMessage and send. serversFor picks the server for a file and its workspace, and
// shareServer starts it once for every editor on that workspace. Types only come from the code module: Monaco stays
// out of the console's bundle.

import type { FileInfo, LspServer } from "./api"
import type { CodeModule, LanguageServer, LspChannel } from "./code/api"
import type { Call } from "./rpc"

const dec = new TextDecoder()
const enc = new TextEncoder()

/** Splits a stream of LSP frames into their bodies: the pieces arrive in any size. */
export class FrameReader {
  private buf = new Uint8Array(0)

  /** The bodies the new bytes complete. */
  push(chunk: Uint8Array): string[] {
    const joined = new Uint8Array(this.buf.length + chunk.length)
    joined.set(this.buf)
    joined.set(chunk, this.buf.length)
    this.buf = joined
    const out: string[] = []
    for (;;) {
      const end = find(this.buf, [13, 10, 13, 10])
      if (end < 0) break
      const m = /content-length:\s*(\d+)/i.exec(dec.decode(this.buf.subarray(0, end)))
      if (!m) throw new Error("an LSP frame without Content-Length")
      const start = end + 4
      const len = Number(m[1])
      if (this.buf.length < start + len) break
      out.push(dec.decode(this.buf.subarray(start, start + len)))
      this.buf = this.buf.slice(start + len)
    }
    return out
  }
}

function find(b: Uint8Array, pat: number[]): number {
  outer: for (let i = 0; i + pat.length <= b.length; i++) {
    for (let j = 0; j < pat.length; j++) if (b[i + j] !== pat[j]) continue outer
    return i
  }
  return -1
}

/** One message as a frame. The length is in bytes, not characters. */
export function frame(content: string): Uint8Array {
  const body = enc.encode(content)
  const head = enc.encode(`Content-Length: ${body.length}\r\n\r\n`)
  const out = new Uint8Array(head.length + body.length)
  out.set(head)
  out.set(body, head.length)
  return out
}

/** A call to Lsp.connect as a channel: token 0 comes from the server, token 1 goes to it. */
export function lspChannel(call: Call): LspChannel {
  const messages: ((m: string) => void)[] = []
  const closes: ((code: number, reason: string) => void)[] = []
  const errors: ((reason: unknown) => void)[] = []
  const early: string[] = []
  let ended: { code: number; reason: string } | undefined
  let sending: Promise<unknown> = Promise.resolve()
  const reader = new FrameReader()

  const end = (code: number, reason: string) => {
    if (ended) return
    ended = { code, reason }
    for (const f of closes) f(code, reason)
  }
  void (async () => {
    try {
      for await (const chunk of call.byteChunks(0)) {
        for (const m of reader.push(chunk)) {
          if (messages.length === 0) early.push(m)
          else for (const f of messages) f(m)
        }
      }
      // The call's own end: a refusal (not installed, not allowed) comes as its error, not as missing bytes.
      await call.result()
      end(1000, "the server ended")
    } catch (e) {
      for (const f of errors) f(e)
      end(1011, e instanceof Error ? e.message : String(e))
    }
  })()

  return {
    send(content) {
      sending = sending.then(() => call.sendBytes(1, frame(content), false)).catch((e) => end(1011, String(e)))
    },
    onMessage(cb) {
      messages.push(cb)
      for (const m of early.splice(0)) cb(m)
    },
    onError: (cb) => void errors.push(cb),
    onClose(cb) {
      closes.push(cb)
      if (ended) cb(ended.code, ended.reason)
    },
    dispose() {
      call.cancel()
      end(1000, "closed")
    },
  }
}

/** What the editor asks of a host to run language servers on it. */
export interface LspHost {
  servers(): Promise<LspServer[]>
  connect(server: string, workspace: string): Call
  stat(path: string): Promise<FileInfo | null>
}

const extensionOf = (path: string) => {
  const name = path.slice(path.lastIndexOf("/") + 1)
  const i = name.lastIndexOf(".")
  return i > 0 ? name.slice(i).toLowerCase() : ""
}

/** The installed server that serves a file's extension, if the host has one. */
export function serverFor(servers: LspServer[], path: string): LspServer | undefined {
  const ext = extensionOf(path)
  return ext ? servers.find((s) => s.available && s.extensions.includes(ext)) : undefined
}

/** The workspace of a file: the nearest folder above it with one of the server's root markers, else its own folder. */
export async function workspaceOf(host: Pick<LspHost, "stat">, server: LspServer, path: string): Promise<string> {
  const here = path.slice(0, path.lastIndexOf("/")) || "/"
  let dir = here
  for (let depth = 0; depth < 12; depth++) {
    for (const marker of server.rootMarkers) {
      if (await host.stat(`${dir === "/" ? "" : dir}/${marker}`).catch(() => null)) return dir
    }
    if (dir === "/") break
    dir = dir.slice(0, dir.lastIndexOf("/")) || "/"
  }
  return here
}

type State = "ready" | "reconnecting" | "stopped"

interface Shared {
  running: Promise<LanguageServer>
  users: number
  listeners: Set<(s: State) => void>
  last?: State
}
const shared = new Map<string, Shared>()

/**
 * Starts a server for a workspace the first time and shares it after: every editor on files of the workspace uses
 * one process. The result releases this editor's use; the last release stops the server.
 */
export async function shareServer(
  key: string,
  start: (emit: (s: State) => void) => Promise<LanguageServer>,
  onState?: (s: State) => void,
): Promise<() => void> {
  let s = shared.get(key)
  if (!s) {
    const fresh: Shared = { running: undefined as never, users: 0, listeners: new Set() }
    fresh.running = start((st) => {
      fresh.last = st
      for (const f of fresh.listeners) f(st)
    })
    s = fresh
    shared.set(key, s)
    s.running.catch(() => shared.delete(key))
  }
  s.users++
  const mine = s
  if (onState) {
    mine.listeners.add(onState)
    if (mine.last) onState(mine.last)
  }
  await mine.running
  let released = false
  return () => {
    if (released) return
    released = true
    if (onState) mine.listeners.delete(onState)
    if (--mine.users === 0) {
      shared.delete(key)
      void mine.running.then((l) => l.dispose()).catch(() => {})
    }
  }
}

/** Where a server for a file runs, and the state it is in, as the editor tells the person. */
export interface LspStatus {
  server: string
  workspace: string
  state: State
}

/**
 * Attaches the host's server for a file's language to every editor of the workspace, if the host has one installed.
 * Needs the code module's first editor to exist. Resolves to a release, or undefined with no server for the file.
 */
export async function attachFor(
  code: CodeModule,
  host: LspHost,
  hostKey: string,
  path: string,
  onState: (s: LspStatus) => void,
): Promise<(() => void) | undefined> {
  const server = serverFor(await host.servers(), path)
  if (!server) return undefined
  const workspace = await workspaceOf(host, server, path)
  return shareServer(
    `${hostKey}|${server.name}|${workspace}`,
    (emit) =>
      code.attachLanguageServer({
        name: server.name,
        languages: server.languages,
        workspace,
        open: async () => lspChannel(host.connect(server.name, workspace)),
        reconnect: {},
        onState: emit,
      }),
    (state) => onState({ server: server.name, workspace, state }),
  )
}
