// A session's attach (rookery.host@1 Sessions.attach) as sparrow.terminal@1's stream: the output token's bytes are
// what it draws, typing goes on the input token, and resizes, focus and the emulator's replies go as control frames
// (one byte kind, a 16-bit little-endian length, the payload).

import type { TerminalStream } from "@aiviarium/sparrow-client/ui"
import type { Call } from "./rpc"

/** The token rookeryd writes an attach's output on (Attached.output). */
export const OUTPUT = 1
/** The tokens the console gives an attach's input and control streams. */
export const INPUT = 2
export const CONTROL = 3

export const CONTROL_KIND = { resize: 1, focus: 2, reply: 3 } as const

/** One control frame. */
export function controlFrame(kind: number, payload: Uint8Array = new Uint8Array()): Uint8Array {
  const out = new Uint8Array(3 + payload.length)
  const v = new DataView(out.buffer)
  v.setUint8(0, kind)
  v.setUint16(1, payload.length, true)
  out.set(payload, 3)
  return out
}

export function sizePayload(cols: number, rows: number): Uint8Array {
  const b = new Uint8Array(4)
  const v = new DataView(b.buffer)
  v.setUint16(0, cols, true)
  v.setUint16(2, rows, true)
  return b
}

export interface StreamOptions {
  observe?: boolean
  /** Also called on each resize: a rookeryd older than control frames takes its size by Sessions.resize. */
  resize?: (cols: number, rows: number) => void
}

/** A TerminalStream over an attach call. */
export function sessionStream(call: Call, o: StreamOptions = {}): TerminalStream {
  const data = new Set<(b: Uint8Array) => void>()
  const closes = new Set<(r?: string) => void>()
  let held: Uint8Array[] | undefined = []
  let ended: { reason?: string } | undefined
  // Each token keeps its own order, so a host that never reads control frames doesn't hold up typing.
  const sending = new Map<number, Promise<unknown>>()
  const end = (reason?: string) => {
    if (ended) return
    ended = { reason }
    for (const f of closes) f(reason)
  }
  const send = (token: number, b: Uint8Array) => {
    if (ended) return
    const prev = sending.get(token) ?? Promise.resolve()
    sending.set(
      token,
      prev.then(() => call.sendBytes(token, b, false)).catch(() => {}),
    )
  }
  void (async () => {
    try {
      // Not after the result: an output with a byte token resolves its result only when the call ends.
      for await (const chunk of call.byteChunks(OUTPUT)) {
        if (held) held.push(chunk)
        else for (const f of data) f(chunk)
      }
      end()
    } catch (e) {
      end(e instanceof Error ? e.message : String(e))
    }
  })()
  let last = ""
  return {
    observe: o.observe,
    onData(fn) {
      data.add(fn)
      const h = held
      held = undefined
      for (const b of h ?? []) fn(b)
      return () => void data.delete(fn)
    },
    onClose(fn) {
      closes.add(fn)
      if (ended) fn(ended.reason)
      return () => void closes.delete(fn)
    },
    input(bytes, automatic) {
      if (o.observe) return
      if (automatic) send(CONTROL, controlFrame(CONTROL_KIND.reply, bytes))
      else send(INPUT, bytes)
    },
    credit() {},
    resize(cols, rows) {
      if (o.observe || `${cols}x${rows}` === last) return
      last = `${cols}x${rows}`
      send(CONTROL, controlFrame(CONTROL_KIND.resize, sizePayload(cols, rows)))
      o.resize?.(cols, rows)
    },
    focus(on) {
      send(CONTROL, controlFrame(CONTROL_KIND.focus, new Uint8Array([on ? 1 : 0])))
    },
  }
}
