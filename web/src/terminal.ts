// A terminal session drawn from the host's own screen (rookery.host@1 Sessions.screen): rookeryd keeps the
// terminal's state, so the console needs no emulator of its own. It reads the screen when the output moved, and
// sends keystrokes with Sessions.write, a few at a time.

import type { Screen, Session, TermSize } from "./api"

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
