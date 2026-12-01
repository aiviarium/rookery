// A terminal session drawn from the host's own screen (rookery.host@1 Sessions.screen): rookeryd keeps the
// terminal's state, so the console needs no emulator of its own. It reads the screen when the output moved, and
// sends keystrokes with Sessions.write, a few at a time.

import type { ByteChannel, TerminalStream } from "@aiviarium/sparrow-client/ui"
import { encodeFrame, FRAME, frameReader, hcFrames } from "@aiviarium/sparrow-client/ui"
import type { Screen, Session, TermSize } from "./api"
import type { Call } from "./rpc"

const enc = new TextEncoder()

export interface KeyLike {
  key: string
  ctrlKey?: boolean
  altKey?: boolean
  metaKey?: boolean
  shiftKey?: boolean
}

const SPECIAL: Record<string, string> = {
  Enter: "\r",
  Backspace: "\x7f",
  Tab: "\t",
  Escape: "\x1b",
  ArrowUp: "\x1b[A",
  ArrowDown: "\x1b[B",
  ArrowRight: "\x1b[C",
  ArrowLeft: "\x1b[D",
  Home: "\x1b[H",
  End: "\x1b[F",
  Delete: "\x1b[3~",
  PageUp: "\x1b[5~",
  PageDown: "\x1b[6~",
  Insert: "\x1b[2~",
}

/** The bytes a key sends to a terminal, or undefined for one that sends nothing (a lone Shift, say). */
export function keyBytes(ev: KeyLike): Uint8Array | undefined {
  if (ev.metaKey) return undefined
  if (ev.shiftKey && ev.key === "Tab") return enc.encode("\x1b[Z")
  const special = SPECIAL[ev.key]
  if (special) return enc.encode(ev.altKey ? `\x1b${special}` : special)
  if (ev.key.length !== 1) return undefined
  if (ev.ctrlKey) {
    const c = ev.key.toLowerCase().charCodeAt(0)
    if (c >= 97 && c <= 122) return new Uint8Array([c - 96]) // ^A … ^Z
    const ctl: Record<string, number> = { "@": 0, " ": 0, "[": 27, "\\": 28, "]": 29, "^": 30, _: 31, "?": 127 }
    if (ev.key in ctl) return new Uint8Array([ctl[ev.key]!])
    return undefined
  }
  return enc.encode(ev.altKey ? `\x1b${ev.key}` : ev.key)
}

/** The size of a terminal that fits a box, given one cell's size in pixels. */
export function fitSize(width: number, height: number, cellW: number, cellH: number): TermSize {
  const cols = Math.max(20, Math.min(400, Math.floor(width / Math.max(1, cellW))))
  const rows = Math.max(5, Math.min(200, Math.floor(height / Math.max(1, cellH))))
  return { cols, rows }
}

/** What a terminal needs from the host. */
export interface TerminalHost {
  screen(session: string): Promise<Screen>
  write(session: string, data: Uint8Array): Promise<unknown>
  resize(session: string, size: TermSize): Promise<unknown>
  get(session: string): Promise<Session | undefined>
}

export interface TerminalOptions {
  /** How often to look at the screen while nothing is typed, and right after typing. */
  idleMs?: number
  busyMs?: number
  /** How long keystrokes gather before they are sent together. */
  batchMs?: number
  setTimer?: (f: () => void, ms: number) => unknown
  clearTimer?: (t: unknown) => void
}

/** One terminal session, followed while it is shown. */
export class TerminalModel {
  screen: Screen | undefined
  ended = false
  error: string | undefined
  private pending: Uint8Array[] = []
  private flushing: Promise<void> | undefined
  private timer: unknown
  private batch: unknown
  private stopped = false
  private fast = 0
  private readonly o: Required<TerminalOptions>

  constructor(
    readonly session: string,
    private readonly host: TerminalHost,
    private readonly onChange: () => void,
    o: TerminalOptions = {},
  ) {
    this.o = {
      idleMs: o.idleMs ?? 600,
      busyMs: o.busyMs ?? 60,
      batchMs: o.batchMs ?? 8,
      setTimer: o.setTimer ?? ((f, ms) => setTimeout(f, ms)),
      clearTimer: o.clearTimer ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>)),
    }
  }

  /** Starts following the screen. */
  start(): void {
    void this.poll()
  }

  stop(): void {
    this.stopped = true
    if (this.timer !== undefined) this.o.clearTimer(this.timer)
    if (this.batch !== undefined) this.o.clearTimer(this.batch)
  }

  /** Reads the screen now; schedules the next read. */
  async poll(): Promise<void> {
    if (this.stopped) return
    this.timer = undefined
    try {
      const s = await this.host.screen(this.session)
      const changed = !this.screen || s.offset !== this.screen.offset || s.cursorCol !== this.screen.cursorCol
      this.screen = s
      this.error = undefined
      if (changed) this.fast = 10 // keep looking closely while output moves
      this.onChange()
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e)
      const info = await this.host.get(this.session).catch(() => undefined)
      if (info?.state === "exited" || !info) this.ended = true
      this.onChange()
      if (this.ended) return
    }
    this.schedule()
  }

  private schedule(): void {
    if (this.stopped || this.timer !== undefined) return
    const ms = this.fast > 0 ? this.o.busyMs : this.o.idleMs
    if (this.fast > 0) this.fast--
    this.timer = this.o.setTimer(() => void this.poll(), ms)
  }

  /** Types bytes into the session. */
  type(data: Uint8Array): void {
    if (this.ended || this.stopped) return
    this.pending.push(data)
    if (this.batch === undefined) this.batch = this.o.setTimer(() => void this.flush(), this.o.batchMs)
  }

  /** Sends what was typed, in order. */
  async flush(): Promise<void> {
    this.batch = undefined
    while (this.flushing) await this.flushing
    if (this.pending.length === 0) return
    const parts = this.pending
    this.pending = []
    const n = parts.reduce((a, p) => a + p.length, 0)
    const all = new Uint8Array(n)
    let o = 0
    for (const p of parts) {
      all.set(p, o)
      o += p.length
    }
    this.flushing = (async () => {
      try {
        await this.host.write(this.session, all)
      } catch (e) {
        this.error = e instanceof Error ? e.message : String(e)
        this.onChange()
      }
    })()
    await this.flushing
    this.flushing = undefined
    // Look at the screen again soon: the program answers what was typed.
    this.fast = 10
    if (this.timer !== undefined) this.o.clearTimer(this.timer)
    this.timer = undefined
    this.schedule()
  }

  async resize(size: TermSize): Promise<void> {
    if (this.ended) return
    const cur = this.screen?.size
    if (cur && cur.cols === size.cols && cur.rows === size.rows) return
    try {
      await this.host.resize(this.session, size)
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e)
      this.onChange()
    }
  }
}

// ---------- herdr core ----------

/** A terminal herdr core keeps, as terminal.list and terminal.get give it. */
export interface HcTerminal {
  address: string
  name?: string | null
  title?: string | null
  argv?: string[]
  state?: string
  cols?: number
  rows?: number
}

const dec = new TextDecoder()

/**
 * A connection to a host's herdr core through Terminals.connect: rookeryd relays `hc connect`, so this speaks hc's
 * protocol itself. A hello line, then frames: JSON-RPC on channel 0, and one channel per attach that
 * sparrow.terminal@1 reads through hcFrames().
 */
export class HcConnection {
  private buf = new Uint8Array(0)
  private helloDone = false
  private hello: Promise<unknown>
  private helloResolve!: (v: unknown) => void
  private helloReject!: (e: unknown) => void
  private nextId = 1
  private pending = new Map<number, { resolve: (v: unknown) => void; reject: (e: unknown) => void }>()
  private subscribers = new Set<(frame: Uint8Array) => void>()
  private early = new Map<number, Uint8Array[]>()
  private claimed = new Set<number>()
  private ends = new Set<(reason?: string) => void>()
  private ended: { reason?: string } | undefined
  private sending: Promise<unknown> = Promise.resolve()
  private readFrames: (chunk: Uint8Array) => void

  constructor(private call: Call) {
    this.hello = new Promise((res, rej) => {
      this.helloResolve = res
      this.helloReject = rej
    })
    this.hello.catch(() => {})
    this.readFrames = frameReader((ch, kind, payload) => this.onFrame(ch, kind, payload))
    void this.pump()
    const hello = {
      jsonrpc: "2.0",
      id: 0,
      method: "hello",
      params: { framed: true, generation: 1, features: ["automatic_input", "resize_notifications"] },
    }
    this.send(enc.encode(`${JSON.stringify(hello)}\n`))
  }

  /** Resolves once the core answered the hello. */
  ready(): Promise<unknown> {
    return this.hello
  }

  private send(b: Uint8Array) {
    this.sending = this.sending.then(() => this.call.sendBytes(1, b, false)).catch((e) => this.end(String(e)))
  }

  private async pump() {
    try {
      for await (const chunk of this.call.byteChunks(0)) {
        if (this.helloDone) {
          this.readFrames(chunk)
          continue
        }
        const all = new Uint8Array(this.buf.length + chunk.length)
        all.set(this.buf)
        all.set(chunk, this.buf.length)
        const nl = all.indexOf(10)
        if (nl < 0) {
          this.buf = all
          continue
        }
        this.helloDone = true
        this.buf = new Uint8Array(0)
        const m = JSON.parse(dec.decode(all.subarray(0, nl)))
        if (m.error) this.helloReject(new Error(m.error.message ?? "hc refused the hello"))
        else this.helloResolve(m.result)
        if (all.length > nl + 1) this.readFrames(all.subarray(nl + 1))
      }
      await this.call.result()
      this.end("the connection ended")
    } catch (e) {
      this.helloReject(e)
      this.end(e instanceof Error ? e.message : String(e))
    }
  }

  private onFrame(ch: number, kind: number, payload: Uint8Array) {
    if (ch === 0 && kind === FRAME.DATA) {
      try {
        const m = JSON.parse(dec.decode(payload))
        const p = typeof m.id === "number" ? this.pending.get(m.id) : undefined
        if (p) {
          this.pending.delete(m.id)
          if (m.error) p.reject(new Error(m.error.message ?? JSON.stringify(m.error)))
          else p.resolve(m.result)
        }
      } catch {
        // an event or a line this client doesn't read
      }
      return
    }
    const frame = encodeFrame(ch, kind, payload)
    // An attach's first paint comes right after its answer: keep it until the stream subscribes.
    if (!this.claimed.has(ch)) {
      const list = this.early.get(ch) ?? []
      list.push(frame)
      this.early.set(ch, list)
      return
    }
    for (const f of this.subscribers) f(frame)
  }

  private end(reason?: string) {
    if (this.ended) return
    this.ended = { reason }
    for (const p of this.pending.values()) p.reject(new Error(reason ?? "ended"))
    this.pending.clear()
    for (const f of this.ends) f(reason)
  }

  /** A JSON-RPC call to the core. */
  rpc<T = unknown>(method: string, params: unknown = {}): Promise<T> {
    if (this.ended) return Promise.reject(new Error(this.ended.reason ?? "ended"))
    const id = this.nextId++
    const p = new Promise<T>((resolve, reject) => this.pending.set(id, { resolve: resolve as (v: unknown) => void, reject }))
    this.send(encodeFrame(0, FRAME.DATA, enc.encode(JSON.stringify({ jsonrpc: "2.0", id, method, params }))))
    return p
  }

  /** Attaches to a terminal and gives its stream for sparrow.terminal@1. close() ends the attach. */
  async attach(terminal: string, opts: { observe?: boolean; cols?: number; rows?: number } = {}) {
    const r = await this.rpc<{ channel: number }>("terminal.attach", {
      terminal,
      cols: opts.cols ?? 80,
      rows: opts.rows ?? 24,
      observe: !!opts.observe,
      resize_notifications: true,
    })
    const ch = r.channel
    const channel: ByteChannel = {
      send: (b) => this.send(b),
      onBytes: (fn) => {
        this.claimed.add(ch)
        this.subscribers.add(fn)
        for (const f of this.early.get(ch) ?? []) fn(f)
        this.early.delete(ch)
        return () => void this.subscribers.delete(fn)
      },
      onEnd: (fn) => {
        this.ends.add(fn)
        if (this.ended) fn(this.ended.reason)
        return () => void this.ends.delete(fn)
      },
    }
    const stream: TerminalStream = hcFrames(channel, ch, { observe: opts.observe })
    return { stream, close: () => this.send(encodeFrame(ch, FRAME.CLOSE)) }
  }

  dispose() {
    this.call.cancel()
    this.end("closed")
  }
}
