// The shared desktop drawn in the console: an RFB (VNC) client, noVNC's, on a byte stream through the hub
// (rookery.host@1 Network.connect to the port workstation/desktop declares). It needs nothing of the shell but the
// session every module has: no local port, no native client, no shell facet.

import { describe } from "./rpc"

/** The part of a call the channel uses: Network.connect's output is byte token 0, the input token 1. */
export interface ByteCall {
  byteChunks(token: number): AsyncIterable<Uint8Array>
  sendBytes(token: number, data: Uint8Array, fin?: boolean): Promise<void>
  cancel(): void
}

/** The input token the channel sends on, as Network.connect's PortConnect.data. */
export const INPUT_TOKEN = 1

type ReadyState = "connecting" | "open" | "closing" | "closed"

export interface CloseEventLike {
  code: number
  reason: string
  wasClean: boolean
}

/**
 * A WebSocket-like duplex on a Network.connect call, which noVNC's RFB takes in place of a URL. It is open once
 * the first byte comes (the host dials the port before it sends any, and a VNC server speaks first); what the call
 * fails with before that is its error.
 */
export class StreamChannel {
  binaryType = "arraybuffer"
  readonly protocol = ""
  readyState: ReadyState = "connecting"
  onopen: ((ev: Event) => void) | null = null
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null
  onerror: ((ev: Event) => void) | null = null
  onclose: ((ev: CloseEventLike) => void) | null = null
  /** What ended the stream, when it failed. */
  error: unknown
  /** Bytes each way, for the status line. */
  received = 0
  sent = 0
  private queue: Promise<void> = Promise.resolve()

  constructor(private readonly call: ByteCall) {
    // RFB attaches its handlers in its constructor, after this one: read from the next microtask.
    queueMicrotask(() => void this.read())
  }

  private async read(): Promise<void> {
    try {
      for await (const chunk of this.call.byteChunks(0)) {
        if (this.readyState === "closed" || this.readyState === "closing") return
        if (this.readyState === "connecting") {
          this.readyState = "open"
          this.onopen?.(new Event("open"))
        }
        this.received += chunk.length
        // A copy of its own: the session reuses nothing, but RFB keeps what it is given only until it is read.
        const data = chunk.buffer.slice(chunk.byteOffset, chunk.byteOffset + chunk.byteLength) as ArrayBuffer
        this.onmessage?.({ data })
      }
      this.finish(true, 1000, "the desktop closed the connection")
    } catch (e) {
      this.fail(e)
    }
  }

  /** Sends bytes in order; RFB hands its send buffer, which it reuses, so they are copied first. */
  send(data: ArrayBuffer | ArrayBufferView): void {
    if (this.readyState !== "open") return
    const bytes =
      data instanceof ArrayBuffer
        ? new Uint8Array(data.slice(0))
        : new Uint8Array(data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength))
    if (!bytes.length) return
    this.sent += bytes.length
    this.queue = this.queue.then(() =>
      this.readyState === "open" ? this.call.sendBytes(INPUT_TOKEN, bytes, false).catch((e) => this.fail(e)) : undefined,
    )
  }

  close(): void {
    if (this.readyState === "closed" || this.readyState === "closing") return
    this.readyState = "closing"
    this.call.cancel()
    // Like a socket, it says it closed after close returns.
    queueMicrotask(() => this.finish(true, 1000, "closed"))
  }

  private fail(e: unknown): void {
    if (this.readyState === "closed") return
    if (this.readyState === "closing") {
      this.finish(true, 1000, "closed")
      return
    }
    this.error = e
    this.onerror?.(new Event("error"))
    this.finish(false, 1006, describe(e))
  }

  private finish(wasClean: boolean, code: number, reason: string): void {
    if (this.readyState === "closed") return
    this.readyState = "closed"
    this.call.cancel()
    this.onclose?.({ code, reason, wasClean })
  }
}

/** What the viewer uses of noVNC's RFB. */
export interface RfbLike {
  scaleViewport: boolean
  resizeSession: boolean
  clipViewport: boolean
  focusOnClick: boolean
  showDotCursor: boolean
  addEventListener(type: string, f: (ev: CustomEvent) => void): void
  disconnect(): void
  sendCredentials(creds: { password?: string; username?: string }): void
  sendCtrlAltDel(): void
  clipboardPasteFrom(text: string): void
  focus(): void
}

export type RfbFactory = (
  target: HTMLElement,
  channel: StreamChannel,
  options: { shared: boolean; credentials?: { password?: string } },
) => RfbLike

/** How the desktop fits the viewer: scaled to it, resized to it on the host, or at its own size. */
export type FitMode = "fit" | "remote" | "actual"

export function applyFit(rfb: RfbLike, mode: FitMode): void {
  rfb.scaleViewport = mode === "fit"
  rfb.resizeSession = mode === "remote"
  rfb.clipViewport = false
}

export type ViewerState =
  /** Not connected, and not trying. */
  | "idle"
  | "connecting"
  | "connected"
  /** The server asks for a password the viewer has not got. */
  | "password"
  /** The connection dropped; it tries again by itself. */
  | "reconnecting"
  /** It ended and does not try again: message says why. */
  | "failed"

export interface ViewerOptions {
  /** Opens Network.connect to the VNC port. */
  open: () => ByteCall
  /** The VNC password, when the viewer can read it. */
  password: () => Promise<string | undefined>
  /** The RFB client, loaded when it is first needed. */
  rfb: () => Promise<RfbFactory>
  onChange: () => void
  /** How many times a dropped connection is tried again, and the first wait (doubled each time). */
  retries?: number
  retryMs?: number
  setTimer?: (f: () => void, ms: number) => unknown
  clearTimer?: (t: unknown) => void
}

/** One desktop connection and what the view shows of it. */
export class DesktopViewer {
  state: ViewerState = "idle"
  message: string | undefined
  /** The desktop's name, from the server. */
  name: string | undefined
  /** The last text the desktop put on its clipboard. */
  clipboard: string | undefined
  mode: FitMode = "fit"
  attempt = 0
  rfb: RfbLike | undefined
  channel: StreamChannel | undefined
  private wanted = false
  private passwordGiven: string | undefined
  private timer: unknown
  private readonly o: Required<Omit<ViewerOptions, "open" | "password" | "rfb" | "onChange">>

  constructor(
    private readonly target: HTMLElement,
    private readonly opts: ViewerOptions,
  ) {
    this.o = {
      retries: opts.retries ?? 3,
      retryMs: opts.retryMs ?? 1000,
      setTimer: opts.setTimer ?? ((f, ms) => setTimeout(f, ms)),
      clearTimer: opts.clearTimer ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>)),
    }
  }

  private set(state: ViewerState, message?: string): void {
    this.state = state
    this.message = message
    this.opts.onChange()
  }

  /** Connects, or connects again; the password is read each time, so a new one is picked up. */
  async connect(): Promise<void> {
    this.stopTimer()
    this.drop()
    this.wanted = true
    if (this.state !== "reconnecting") {
      this.attempt = 0
      this.set("connecting")
    }
    let password = this.passwordGiven
    let make: RfbFactory
    try {
      make = await this.opts.rfb()
      if (password === undefined) password = await this.opts.password().catch(() => undefined)
    } catch (e) {
      this.wanted = false
      this.set("failed", describe(e))
      return
    }
    if (!this.wanted || this.rfb) return
    let channel: StreamChannel
    let rfb: RfbLike
    try {
      channel = new StreamChannel(this.opts.open())
      rfb = make(this.target, channel, { shared: true, credentials: password ? { password } : undefined })
    } catch (e) {
      this.wanted = false
      this.set("failed", describe(e))
      return
    }
    this.channel = channel
    this.rfb = rfb
    applyFit(rfb, this.mode)
    rfb.focusOnClick = true
    rfb.showDotCursor = true
    const mine = () => this.rfb === rfb
    let connected = false
    rfb.addEventListener("connect", () => {
      if (!mine()) return
      connected = true
      this.attempt = 0
      this.set("connected")
    })
    rfb.addEventListener("credentialsrequired", () => {
      if (!mine()) return
      this.set("password")
    })
    rfb.addEventListener("securityfailure", (ev) => {
      if (!mine()) return
      const d = ev.detail as { status?: number; reason?: string } | undefined
      this.wanted = false
      this.passwordGiven = undefined
      this.set("failed", `The desktop refused the login${d?.reason ? `: ${d.reason}` : ""}.`)
    })
    rfb.addEventListener("desktopname", (ev) => {
      if (!mine()) return
      this.name = (ev.detail as { name?: string } | undefined)?.name
      this.opts.onChange()
    })
    rfb.addEventListener("clipboard", (ev) => {
      if (!mine()) return
      this.clipboard = (ev.detail as { text?: string } | undefined)?.text
      this.opts.onChange()
    })
    rfb.addEventListener("disconnect", () => {
      if (!mine()) return
      this.rfb = undefined
      this.channel = undefined
      if (!this.wanted || this.state === "failed") return
      const why = channel.error !== undefined ? describe(channel.error) : undefined
      // A connection that never came up fails at once: trying again gives the same answer.
      if (!connected && this.state !== "reconnecting") {
        this.wanted = false
        this.set("failed", why ?? "The desktop closed the connection before it was ready.")
        return
      }
      if (this.attempt >= this.o.retries) {
        this.wanted = false
        this.set("failed", why ?? "The connection to the desktop was lost.")
        return
      }
      const ms = this.o.retryMs * 2 ** this.attempt
      this.attempt++
      this.set("reconnecting", why ?? "The connection to the desktop was lost.")
      this.timer = this.o.setTimer(() => {
        this.timer = undefined
        void this.connect()
      }, ms)
    })
  }

  /** Gives the password the server asked for, and keeps it for reconnecting. */
  sendPassword(password: string): void {
    this.passwordGiven = password
    if (this.rfb && this.state === "password") {
      this.set("connecting")
      this.rfb.sendCredentials({ password })
    } else void this.connect()
  }

  disconnect(): void {
    this.wanted = false
    this.stopTimer()
    this.drop()
    this.set("idle")
  }

  setMode(mode: FitMode): void {
    this.mode = mode
    if (this.rfb) applyFit(this.rfb, mode)
    this.opts.onChange()
  }

  ctrlAltDel(): void {
    this.rfb?.sendCtrlAltDel()
    this.rfb?.focus()
  }

  /** Puts text on the desktop's clipboard. */
  paste(text: string): void {
    this.rfb?.clipboardPasteFrom(text)
    this.rfb?.focus()
  }

  focus(): void {
    this.rfb?.focus()
  }

  /** Lets go of the connection; its events are ignored from here on. */
  private drop(): void {
    const r = this.rfb
    this.rfb = undefined
    this.channel = undefined
    try {
      r?.disconnect()
    } catch {
      // already gone
    }
  }

  private stopTimer(): void {
    if (this.timer !== undefined) this.o.clearTimer(this.timer)
    this.timer = undefined
  }
}

type RfbClass = new (target: HTMLElement, channel: unknown, options: unknown) => RfbLike
let rfbClass: RfbClass | undefined

/** noVNC's RFB, loaded when a desktop is first opened, so the rest of the console starts without it. */
export async function loadNovnc(): Promise<RfbFactory> {
  // lib/rfb.js is CommonJS marked __esModule: an import gives { default: module.exports }, and the class is
  // module.exports.default. Unwrap until the class, whichever way a bundler hands it over.
  if (!rfbClass) {
    let m: unknown = await import("@novnc/novnc/lib/rfb")
    for (let i = 0; i < 3 && typeof m !== "function"; i++) m = (m as { default?: unknown } | undefined)?.default
    if (typeof m !== "function") throw new Error("noVNC's RFB did not load")
    rfbClass = m as RfbClass
  }
  const C = rfbClass
  return (target, channel, options) => new C(target, channel, options)
}
