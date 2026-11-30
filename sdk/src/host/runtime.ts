// The server half's runtime, which the extension host runs in each plugin's worker. It gives the
// plugin its rk, compiles its facets, and runs what the host relays: calls of its methods and
// attempts of its jobs. Every call it makes goes through the transport, which names whom it acts
// for: the plugin itself, or the relayed call or job it serves; the host stamps the matching token.
import type { schema } from "@aiviarium/sparrow"
import { type Api, type CallOptions, makeApi } from "../api"
import { makeData } from "../data"
import { RookeryError } from "../errors"
import { compileFacet, type Desc, fromWire, type MethodDesc, toWire } from "../facet"
import type { exthost, jobs, ValueMap } from "../generated"
import { makeSettings } from "../settings"
import { type Disposable, disposable } from "../types"
import { fromValue, fromValueMap, toValue, toValueMap } from "../value"
import {
  type Ctx,
  type FacetBuilder,
  type FacetOptions,
  isHostPlugin,
  type Job,
  type JobOptions,
  type JobRun,
  type LogLevel,
  type MethodSpec,
  type Rookery,
} from "./types"

/** What the runtime reaches of the host. as is a relayed call's or job's callId, or undefined for the plugin. */
export interface HostTransport {
  unary(
    as: string | undefined,
    facet: string,
    method: string,
    input: unknown,
    opts?: CallOptions,
  ): Promise<unknown>
  stream(
    as: string | undefined,
    facet: string,
    method: string,
    input: unknown,
    opts?: CallOptions,
  ): AsyncIterable<unknown>
  /** The plugin's facets changed after it activated. */
  facets(facets: schema.Facet[]): void
  log(level: LogLevel, message: string): void
}

/** A call the host relays to one of the plugin's methods. */
export interface Invocation {
  callId: string
  facet: string
  method: string
  input: unknown
  principal: string
  /** The space the call is made in, which the caller may view. */
  space?: string
  /** When the call must end, in ms since the epoch. */
  deadline?: number
}

/** An attempt of a job of a kind the plugin handles. */
export interface JobAttempt {
  callId: string
  kind: string
  id: string
  attempt: number
  maxAttempts: number
  subject: string | null
  params: ValueMap
  deadline?: number
}

interface MethodEntry {
  desc: MethodDesc
  input: Desc
  output: Desc
  run: (ctx: Ctx, input: unknown) => unknown
}

interface FacetEntry {
  service: string
  methods: Map<string, MethodEntry>
}

const EXTHOST = "rookery.exthost"

/** Arguments as one line, as console.log would print them. */
export function format(args: unknown[]): string {
  return args
    .map((a) => {
      if (typeof a === "string") return a
      if (a instanceof Error) return a.stack ?? a.message
      try {
        return JSON.stringify(a)
      } catch {
        return String(a)
      }
    })
    .join(" ")
}

const pascal = (s: string) =>
  s
    .split(/[^A-Za-z0-9]+/)
    .filter(Boolean)
    .map((w) => w[0]!.toUpperCase() + w.slice(1))
    .join("") || "Plugin"

export class HostRuntime {
  readonly rk: Rookery
  private readonly facetDefs = new Map<string, FacetEntry>()
  private readonly kinds = new Map<string, JobRun>()
  private readonly pendingKinds: Promise<unknown>[] = []
  private readonly running = new Map<string, AbortController>()
  private readonly disposers: Array<() => unknown> = []
  private active = false
  private readonly version: string

  constructor(
    readonly plugin: string,
    readonly manifest: Record<string, any>,
    private readonly transport: HostTransport,
  ) {
    const v = String(manifest.version ?? "")
    this.version = /^\d+\.\d+\.\d+$/.test(v) ? v : "0.0.0"
    const api = this.apiAs(undefined)
    const log =
      (level: LogLevel) =>
      (...a: unknown[]) =>
        transport.log(level, format(a))
    this.rk = Object.freeze({
      id: plugin,
      manifest,
      log: { debug: log("debug"), info: log("info"), warn: log("warn"), error: log("error") },
      api,
      storage: this.storage(api),
      data: makeData(api, plugin),
      settings: makeSettings(api, plugin),
      jobs: {
        handle: (kind: string, a: JobOptions | JobRun, b?: JobRun) =>
          typeof a === "function" ? this.handle(kind, {}, a) : this.handle(kind, a, b!),
        enqueue: async (kind, params = {}, opts = {}) => {
          const ref = await api.jobs.enqueue({ kind, params: toValueMap(params), ...opts } as jobs.Enqueue)
          return { id: ref.id }
        },
      },
      facet: (name, build, opts) => this.facet(name, build, opts),
      onDispose: (fn) => {
        this.disposers.push(fn)
      },
    } satisfies Rookery)
    this.facetDefs.set("", { service: pascal(plugin), methods: new Map() })
  }

  /** The facet name of a facet the plugin declares. */
  facetName(name: string): string {
    return name ? `rookery.p.${this.plugin}.${name}` : `rookery.p.${this.plugin}`
  }

  private apiAs(as: string | undefined): Api {
    return makeApi({
      unary: (facet, method, input, opts) => this.transport.unary(as, facet, method, input, opts),
      stream: (facet, method, input, opts) => this.transport.stream(as, facet, method, input, opts),
    })
  }

  private storage(api: Api): Rookery["storage"] {
    const key = (key: string, o: { scope?: string; space?: string } = {}) => ({
      namespace: this.plugin,
      scope: (o.scope ?? (o.space ? "space" : "global")) as "global" | "space" | "user",
      ...(o.space ? { space: o.space } : {}),
      key,
    })
    return {
      get: async (k, o) => {
        const e = await api.storage.get(key(k, o), o)
        return e ? fromValue(e.value) : null
      },
      set: (k, value, o) =>
        api.storage.set(
          {
            key: key(k, o),
            value: toValue(value),
            ...(o?.ifRevision !== undefined ? { ifRevision: o.ifRevision } : {}),
          },
          o,
        ),
      delete: (k, o) => api.storage.delete({ key: key(k, o) }, o),
      list: async (prefix = "", o = {}) => {
        const { namespace, scope, space } = { ...key("", o), space: o.space }
        const p = await api.storage.list(
          {
            namespace,
            scope,
            ...(space ? { space } : {}),
            prefix,
            ...(o.after !== undefined ? { after: o.after } : {}),
            ...(o.limit !== undefined ? { limit: o.limit } : {}),
          },
          o,
        )
        return {
          entries: p.entries.map((e) => ({ key: e.key, value: fromValue(e.value), revision: e.revision })),
          ...(p.next !== undefined ? { next: p.next } : {}),
        }
      },
    }
  }

  private facet(name: string, build: (f: FacetBuilder) => void, opts: FacetOptions = {}): Disposable {
    if (name && !/^[a-z][a-z0-9-]*$/.test(name))
      throw new RookeryError(
        "invalid_argument",
        `${JSON.stringify(name)} is not a facet name (a-z, 0-9 and -)`,
      )
    const entry: FacetEntry = {
      service: opts.service ?? pascal(name || this.plugin),
      methods: new Map(),
    }
    const old = this.facetDefs.get(name)
    if (old && (name !== "" || old.methods.size > 0))
      throw new RookeryError("already_exists", `facet ${this.facetName(name)} is declared twice`)
    const add = <I, O>(
      mname: string,
      spec: MethodSpec<I, O>,
      run: (ctx: Ctx, input: I) => unknown,
      stream: boolean,
    ) => {
      entry.methods.set(mname, {
        desc: {
          name: mname,
          input: spec.input.desc,
          output: spec.output.desc,
          stream,
          level: spec.level ?? "use",
          ...(spec.doc ? { doc: spec.doc } : {}),
          ...(spec.idempotent ? { idempotent: true } : {}),
        },
        input: spec.input.desc,
        output: spec.output.desc,
        run: run as (ctx: Ctx, input: unknown) => unknown,
      })
      return builder
    }
    const builder: FacetBuilder = {
      method: (n, spec, run) => add(n, spec, run, false),
      stream: (n, spec, run) => add(n, spec, run, true),
    }
    build(builder)
    // Compiling checks the declaration now, where the plugin's stack shows.
    compileFacet(
      this.facetName(name),
      this.version,
      entry.service,
      [...entry.methods.values()].map((m) => m.desc),
    )
    this.facetDefs.set(name, entry)
    this.changed()
    return disposable(() => {
      if (this.facetDefs.get(name) !== entry) return
      if (name === "") this.facetDefs.set("", { service: entry.service, methods: new Map() })
      else this.facetDefs.delete(name)
      this.changed()
    })
  }

  private changed() {
    if (this.active) this.transport.facets(this.facets())
  }

  /** The plugin's facets, compiled, each with facet ID 0. */
  facets(): schema.Facet[] {
    return [...this.facetDefs.entries()]
      .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
      .map(([name, e]) =>
        compileFacet(
          this.facetName(name),
          this.version,
          e.service,
          [...e.methods.values()].map((m) => m.desc),
        ),
      )
  }

  private handle(kind: string, o: JobOptions, run: JobRun): Disposable {
    if (!kind.startsWith(`${this.plugin}.`) || kind.length === this.plugin.length + 1)
      throw new RookeryError(
        "invalid_argument",
        `${this.plugin} handles only job kinds ${this.plugin}.<name>, not ${kind}`,
      )
    if (this.kinds.has(kind)) throw new RookeryError("already_exists", `job kind ${kind} is handled already`)
    this.kinds.set(kind, run)
    const input: exthost.JobKind = {
      kind,
      ...(o.maxAttempts !== undefined ? { maxAttempts: o.maxAttempts } : {}),
      ...(o.timeoutMs !== undefined ? { timeoutMs: o.timeoutMs } : {}),
    }
    const p = this.transport.unary(undefined, EXTHOST, "ExtHost.handle", input)
    if (this.active)
      p.catch((e) =>
        this.transport.log("error", `cannot handle job kind ${kind}: ${RookeryError.from(e).message}`),
      )
    else this.pendingKinds.push(p)
    return disposable(() => {
      if (this.kinds.get(kind) !== run) return
      this.kinds.delete(kind)
      this.transport
        .unary(undefined, EXTHOST, "ExtHost.unhandle", kind)
        .catch((e) =>
          this.transport.log(
            "warn",
            `cannot stop handling job kind ${kind}: ${RookeryError.from(e).message}`,
          ),
        )
    })
  }

  /** Runs the plugin's module and answers its facets once its job kinds are registered. */
  async activate(mod: { default?: unknown }): Promise<schema.Facet[]> {
    const plugin = mod?.default
    if (!isHostPlugin(plugin))
      throw new RookeryError(
        "invalid_argument",
        `the host module of ${this.plugin} must \`export default defineServer((rk) => { ... })\``,
      )
    const cleanup = await plugin.activate(this.rk)
    if (typeof cleanup === "function") this.disposers.push(cleanup as () => unknown)
    await Promise.all(this.pendingKinds)
    this.pendingKinds.length = 0
    const out = this.facets()
    this.active = true
    return out
  }

  private controller(callId: string, deadline: number | undefined): AbortController {
    const ac = new AbortController()
    this.running.set(callId, ac)
    if (deadline !== undefined) {
      const timer = setTimeout(
        () => ac.abort(new RookeryError("deadline_exceeded", "the call's deadline passed")),
        Math.max(0, deadline - Date.now()),
      )
      ac.signal.addEventListener("abort", () => clearTimeout(timer), { once: true })
    }
    return ac
  }

  /** Runs a relayed call. A stream's items go to emit; the call answers the encoded output, or null for a stream. */
  async invoke(inv: Invocation, emit?: (item: unknown) => Promise<void>): Promise<unknown> {
    const suffix = inv.facet === this.facetName("") ? "" : inv.facet.slice(this.facetName("").length + 1)
    const m = this.facetDefs.get(suffix)?.methods.get(inv.method)
    if (!m) throw new RookeryError("unimplemented", `${inv.facet} has no method ${inv.method}`)
    const ac = this.controller(inv.callId, inv.deadline)
    try {
      const api = this.apiAs(inv.callId)
      const user = inv.principal.startsWith("user:") ? inv.principal.slice(5) : null
      const ctx: Ctx = {
        callId: inv.callId,
        principal: inv.principal,
        user,
        space: inv.space ?? null,
        signal: ac.signal,
        api,
        data: makeData(api, this.plugin),
        settings: makeSettings(api, this.plugin, inv.space ? { space: inv.space } : undefined),
      }
      const input = fromWire(m.input, inv.input)
      if (!m.desc.stream) return toWire(m.output, await m.run(ctx, input))
      const items = m.run(ctx, input) as AsyncIterable<unknown> | Iterable<unknown>
      for await (const item of items) {
        if (ac.signal.aborted) throw RookeryError.from(ac.signal.reason)
        await emit?.(toWire(m.output, item))
      }
      return null
    } finally {
      this.running.delete(inv.callId)
    }
  }

  /** Runs one attempt of a job and answers its result as a Value. */
  async job(j: JobAttempt): Promise<unknown> {
    const run = this.kinds.get(j.kind)
    if (!run) throw new RookeryError("not_found", `${this.plugin} handles no job kind ${j.kind}`)
    const ac = this.controller(j.callId, j.deadline)
    try {
      const job: Job = {
        id: j.id,
        kind: j.kind,
        attempt: j.attempt,
        maxAttempts: j.maxAttempts,
        subject: j.subject,
        signal: ac.signal,
        progress: async (done, total, note) => {
          await this.transport.unary(j.callId, EXTHOST, "ExtHost.jobProgress", {
            done: Math.max(0, Math.floor(done)),
            ...(total !== undefined ? { total: Math.max(0, Math.floor(total)) } : {}),
            ...(note ? { note } : {}),
          })
        },
        log: async (text, level = "info") => {
          await this.transport.unary(j.callId, EXTHOST, "ExtHost.jobLog", { level, text })
        },
      }
      return toValue(await run(job, fromValueMap(j.params)))
    } finally {
      this.running.delete(j.callId)
    }
  }

  /** Aborts a running call or job. */
  cancel(callId: string, reason?: string) {
    this.running
      .get(callId)
      ?.abort(new RookeryError("cancelled", reason ? `cancelled: ${reason}` : "cancelled"))
  }

  /** Runs the plugin's cleanup, last registered first. */
  async dispose(): Promise<void> {
    this.active = false
    for (const ac of this.running.values())
      ac.abort(new RookeryError("unavailable", "the plugin is stopping"))
    for (const fn of this.disposers.splice(0).reverse()) {
      try {
        await fn()
      } catch (e) {
        this.transport.log("error", `cleanup failed: ${format([e])}`)
      }
    }
  }
}
