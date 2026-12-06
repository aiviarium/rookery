// A worker's side of its message port: the calls it makes through the main thread, and the answers
// it gets back.
import type { CallOptions } from "@rookery/sdk/api"
import { type ErrorBody, RookeryError } from "@rookery/sdk/errors"
import type { FromWorker, ToWorker } from "./protocol"

type Answer = Extract<ToWorker, { type: "result" | "item" | "end" }>

interface Pending {
  answer(m: Answer): void
}

export class Port {
  private nextId = 1
  private readonly pending = new Map<number, Pending>()

  constructor(
    private readonly send: (m: FromWorker) => void,
    private readonly token?: string,
  ) {}

  post(m: FromWorker) {
    this.send(m)
  }

  /** Delivers an answer from the main thread; false when m is no answer. */
  answer(m: ToWorker): boolean {
    if (m.type !== "result" && m.type !== "item" && m.type !== "end") return false
    this.pending.get(m.id)?.answer(m)
    return true
  }

  private watch(id: number, signal: AbortSignal | undefined, onAbort: () => void): () => void {
    if (!signal) return () => {}
    const abort = () => {
      this.post({ type: "close", id })
      onAbort()
    }
    if (signal.aborted) queueMicrotask(abort)
    else signal.addEventListener("abort", abort, { once: true })
    return () => signal.removeEventListener("abort", abort)
  }

  unary(
    as: string | undefined,
    facet: string,
    method: string,
    input: unknown,
    opts: CallOptions = {},
  ): Promise<unknown> {
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      const unwatch = this.watch(id, opts.signal, () => {
        this.pending.delete(id)
        reject(RookeryError.from(opts.signal?.reason ?? new RookeryError("cancelled", "cancelled")))
      })
      this.pending.set(id, {
        answer: (m) => {
          if (m.type !== "result") return
          this.pending.delete(id)
          unwatch()
          if (m.error) reject(errorOf(m.error))
          else resolve(m.result ?? null)
        },
      })
      this.post({
        type: "call",
        id,
        op: "unary",
        ...(as !== undefined ? { as } : {}),
        ...(this.token !== undefined ? { token: this.token } : {}),
        facet,
        method,
        input,
        ...(opts.timeoutMs !== undefined ? { timeoutMs: opts.timeoutMs } : {}),
      })
    })
  }

  stream(
    as: string | undefined,
    facet: string,
    method: string,
    input: unknown,
    opts: CallOptions = {},
  ): AsyncIterable<unknown> {
    const port = this
    return {
      async *[Symbol.asyncIterator]() {
        const id = port.nextId++
        const items: unknown[] = []
        let end: { error?: ErrorBody } | undefined
        let wake: (() => void) | undefined
        const unwatch = port.watch(id, opts.signal, () => {
          end ??= {
            error: RookeryError.from(
              opts.signal?.reason ?? new RookeryError("cancelled", "cancelled"),
            ).toBody(),
          }
          wake?.()
        })
        port.pending.set(id, {
          answer: (m) => {
            if (m.type === "item") items.push(m.item)
            else if (m.type === "end") end ??= m.error ? { error: m.error } : {}
            wake?.()
          },
        })
        port.post({
          type: "call",
          id,
          op: "stream",
          ...(as !== undefined ? { as } : {}),
          ...(port.token !== undefined ? { token: port.token } : {}),
          facet,
          method,
          input,
          ...(opts.timeoutMs !== undefined ? { timeoutMs: opts.timeoutMs } : {}),
        })
        let finished = false
        try {
          for (;;) {
            if (items.length) {
              yield items.shift()
              continue
            }
            if (end) {
              finished = true
              if (end.error) throw errorOf(end.error)
              return
            }
            await new Promise<void>((r) => {
              wake = r
            })
            wake = undefined
          }
        } finally {
          port.pending.delete(id)
          unwatch()
          if (!finished) port.post({ type: "close", id })
        }
      },
    }
  }

  /** Sends an item of a relayed call's stream, and waits until it is sent. */
  emit(callId: string, item: unknown): Promise<void> {
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      this.pending.set(id, {
        answer: (m) => {
          if (m.type !== "result") return
          this.pending.delete(id)
          if (m.error) reject(errorOf(m.error))
          else resolve()
        },
      })
      this.post({ type: "call", id, op: "emit", callId, item })
    })
  }
}

export function errorOf(b: ErrorBody): RookeryError {
  return new RookeryError(b.code, b.message, b.detail)
}

/** An error as it crosses the port. */
export function bodyOf(e: unknown): ErrorBody {
  return RookeryError.from(e).toBody()
}
