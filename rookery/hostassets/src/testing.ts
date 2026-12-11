// A bridge for tests, with no browser and no hub: the assets are driven as messages. The calls it takes are checked
// against the schemas of the facets they are made on, which the Go test writes from the interfaces
// (HOSTASSETS_SCHEMA), so a method or an input field that does not exist fails here as it would on a hub.
import { readFileSync } from 'node:fs'
import type { CodeBridge, CodeCall, CodeContext, CodeTheme } from 'sparrow-code'

interface MethodSchema {
  /** The names of the input's fields where it is a struct, none where it is a scalar. */
  fields?: string[]
  /** The JSON pointers of the input's byte streams. */
  streams: string[]
}
type Schemas = Record<string, Record<string, MethodSchema>>

let loaded: Schemas | undefined
const schemas = (): Schemas => (loaded ??= JSON.parse(readFileSync(process.env.HOSTASSETS_SCHEMA ?? '', 'utf8')) as Schemas)

/** The end of a call, as a test scripts it. */
export interface Remote {
  /** What the call was given. */
  readonly input: any
  /** What the caller wrote, by the pointer of the stream. */
  readonly written: { path: string; bytes: Uint8Array; fin: boolean }[]
  readonly closed: boolean
  readonly cancelled: boolean
  /** Sends bytes of the output's byte stream. */
  emit(path: string, bytes: Uint8Array | string): void
  /** Ends the call with a result. */
  end(value?: unknown): void
  /** Ends the call with a problem's title and, where it has one, the code the bridge gives. */
  fail(title: string, code?: number): void
}

export type Unary = (input: any, facet: string) => unknown
export type Streamed = (remote: Remote, facet: string) => void

export interface Script {
  /** Answers each call of a single value, by method. A thrown error is the call's failure. */
  calls?: Record<string, Unary>
  /** Starts each streaming call, by method. */
  streams?: Record<string, Streamed>
}

export const theme = (tokens: Record<string, string> = {}): CodeTheme => ({ kind: 'dark', tokens })

/** An error as the bridge gives it: the problem's title, and the JSON-RPC code of its status. */
export const problem = (title: string, status: number): Error => Object.assign(new Error(title), { code: -32000 - (status - 400) })

export class TestBridge implements CodeBridge {
  readonly context: CodeContext
  /** Every call made, in order. */
  readonly made: { method: string; input: unknown; facet: string }[] = []
  /** The calls of the streams still to be seen, by method. */
  readonly remotes: Record<string, Remote[]> = {}
  readonly opened: unknown[] = []
  state: unknown
  private themes: ((t: CodeTheme) => void)[] = []

  /** `facets` names the interface each facet implements: `{'host.0123': 'rookery.host'}`. The frame's own facet is the first. */
  constructor(
    private readonly facets: Record<string, string>,
    private readonly script: Script,
    context: Partial<CodeContext> = {},
  ) {
    this.context = { host: 'web', hub: 'https://hub.test', facet: Object.keys(facets)[0], theme: theme(), ...context }
  }

  private check(method: string, input: unknown, facet: string | undefined): string {
    const f = facet ?? this.context.facet
    const iface = this.facets[f]
    if (!iface) throw new Error(`no facet ${f}`)
    const m = schemas()[iface]?.[method]
    if (!m) throw new Error(`${iface} has no method ${method}`)
    if (m.fields && input !== undefined && input !== null) {
      if (typeof input !== 'object') throw new Error(`${method} takes an object, not ${typeof input}`)
      for (const k of Object.keys(input)) if (!m.fields.includes(k)) throw new Error(`${method} has no input field ${k}; it has ${m.fields.join(', ')}`)
    }
    if (!m.fields && typeof input === 'object' && input !== null) throw new Error(`${method} takes a single value`)
    this.made.push({ method, input, facet: f })
    return f
  }

  async call(method: string, input?: unknown, facet?: string): Promise<unknown> {
    const f = this.check(method, input, facet)
    const handler = this.script.calls?.[method]
    if (!handler) throw new Error(`the test scripts no call of ${method}`)
    return handler(input, f)
  }

  stream(method: string, input?: unknown, facet?: string): CodeCall {
    const f = this.check(method, input, facet)
    const streams = schemas()[this.facets[f]][method].streams
    const handler = this.script.streams?.[method]
    if (!handler) throw new Error(`the test scripts no stream of ${method}`)
    const items: unknown[] = []
    const written: Remote['written'] = []
    let ended = false
    let wake: (() => void) | undefined
    let settle!: { resolve(v: unknown): void; reject(e: Error): void }
    const done = new Promise<unknown>((resolve, reject) => (settle = { resolve, reject }))
    done.catch(() => {})
    const finish = (v?: unknown, e?: Error) => {
      if (ended) return
      ended = true
      if (e) settle.reject(e)
      else settle.resolve(v)
      wake?.()
    }
    let ondata: CodeCall['ondata']
    const early: [string, Uint8Array][] = []
    const flags = { closed: false, cancelled: false }
    const remote: Remote = {
      input,
      written,
      get closed() {
        return flags.closed
      },
      get cancelled() {
        return flags.cancelled
      },
      emit(path, bytes) {
        const b = typeof bytes === 'string' ? new TextEncoder().encode(bytes) : bytes
        if (ondata) ondata(path, b, false)
        else early.push([path, b])
      },
      end: (v) => finish(v),
      fail: (title, code) => finish(undefined, Object.assign(new Error(title), code === undefined ? {} : { code })),
    }
    const call: CodeCall = {
      done,
      send: (v) => void items.push(v),
      async write(path, bytes, fin = false) {
        if (!streams.includes(path)) throw new Error(`${method} has no input byte stream at ${JSON.stringify(path)}; it has ${streams.join(', ') || 'none'}`)
        if (ended) throw new Error('the call is over')
        written.push({ path, bytes: bytes.slice(), fin })
      },
      close: () => void (flags.closed = true),
      cancel() {
        flags.cancelled = true
        finish()
      },
      get ondata() {
        return ondata
      },
      set ondata(h) {
        ondata = h
        for (const [p, b] of early.splice(0)) h?.(p, b, false)
      },
      async *[Symbol.asyncIterator]() {
        for (;;) {
          while (items.length) yield items.shift()
          if (ended) return
          await new Promise<void>((r) => (wake = r))
        }
      },
    }
    ;(this.remotes[method] ??= []).push(remote)
    queueMicrotask(() => handler(remote, f))
    return call
  }

  async open(target: unknown): Promise<void> {
    this.opened.push(target)
  }
  async notify(): Promise<void> {}
  async getState(): Promise<unknown> {
    return this.state
  }
  async setState(state: unknown): Promise<void> {
    this.state = state
  }
  resize(): void {}

  on(event: 'theme' | 'context', h: (p: any) => void): { dispose(): void } {
    if (event === 'theme') this.themes.push(h)
    return { dispose: () => (this.themes = this.themes.filter((x) => x !== h)) }
  }

  /** Tells the frame its theme changed. */
  wear(t: CodeTheme) {
    this.context.theme = t
    for (const h of this.themes) h(t)
  }
}

/** Lets what is pending run: promise callbacks and timers that are due. */
export const settle = () => new Promise<void>((r) => setTimeout(r, 5))

/** Waits until `ok` holds, for at most a second. */
export async function until(ok: () => boolean, what = 'the condition'): Promise<void> {
  for (let i = 0; i < 200; i++) {
    if (ok()) return
    await new Promise((r) => setTimeout(r, 5))
  }
  throw new Error(`gave up waiting for ${what}`)
}
