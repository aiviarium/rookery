// The extension host's main thread: one Sparrow session with rookery serve, on the pipe binding. Go
// started this process, so Go is the server and the host the client (core 4.7). The host publishes
// rookery.ext, the facets of every active plugin and those of the built-ins; each plugin's host half
// runs in a worker of its own, which reaches the session only through this thread.
//
// Who a call acts for: Go gives each plugin a token when it activates it, and a fresh token with
// every call it relays to the plugin or job it runs. The tokens stay on this thread; a worker names
// an invocation by its local call id, and this thread stamps the matching token on what the worker
// calls. Go reads the plugin and the person from the token alone, so a worker cannot speak for
// another plugin or another person through the API. Workers share this process, so they are not a
// sandbox against a plugin that means harm: they keep a plugin's mistakes from reaching others.
import { Worker } from "node:worker_threads"
import {
  type CallContext,
  type Conn,
  type Facet,
  makeSchema,
  Router,
  Session,
  SparrowError,
} from "@aiviarium/sparrow"
import { RookeryError } from "@rookery/sdk/errors"
import type { ErrorBody } from "@rookery/sdk/generated"
import type { Invoke, CallContext as InvokeContext, Registration } from "@rookery/sdk/runtime/host"
import { fromValue, toValue } from "@rookery/sdk/value"
import { bridge, fromSparrow, toSparrow } from "./bridge"
import type { Builtin, BuiltinLink } from "./builtins"
import type { FromWorker, ToWorker, TransformData, TransformMessage, WorkerData } from "./protocol"
import { EXT, EXTHOST, extFacet, PRINCIPAL, pluginFacetName, pluginFacets, TOKEN } from "./schema"

/** A module beside this one: its source when the host runs from source, its bundle in `dist/`. */
function sibling(name: string): URL {
  return new URL(import.meta.url.endsWith(".ts") ? `./${name}.ts` : `./${name}.js`, import.meta.url)
}

const DEACTIVATE_GRACE_MS = 3000
/** How long a relayed call may run when the caller sent no deadline. */
const DEFAULT_DEADLINE_MS = 300_000

interface Waiting {
  resolve: (v: unknown) => void
  reject: (e: RookeryError) => void
}

interface Slot {
  plugin: string
  version: string
  worker: Worker
  token: string
  waiting: Map<number, Waiting>
  registrations: Registration[]
  facets: Facet[]
  /** Tokens of the invocations running, by local call id. */
  invocations: Map<string, string>
  /** The relayed calls of streaming methods, by local call id. */
  streams: Map<string, CallContext>
  stopping: boolean
}

export interface ExtOptions {
  builtins?: Builtin[]
  log?: (line: string) => void
}

export class Ext {
  session!: Session
  private readonly slots = new Map<string, Slot>()
  private readonly ids = new Map<string, number>()
  private nextFacetId = 16
  private nextId = 1
  private readonly builtins: Builtin[]
  private readonly stopping = new AbortController()
  private publishing: Promise<void> = Promise.resolve()
  private readonly log: (line: string) => void

  constructor(opts: ExtOptions = {}) {
    this.builtins = opts.builtins ?? []
    this.log = opts.log ?? ((l) => process.stderr.write(`${l}\n`))
  }

  /** The facet ID of a name: the same for as long as this host runs. */
  facetId = (name: string): number => {
    let id = this.ids.get(name)
    if (id === undefined) {
      id = this.nextFacetId++
      this.ids.set(name, id)
    }
    return id
  }

  /** Connects to rookery serve on conn and serves until the session ends. */
  async connect(conn: Conn): Promise<Session> {
    const router = new Router()
    router.handle(EXT, "activate", (input) => this.activate(input))
    router.handle(EXT, "deactivate", async (plugin: string) => {
      await this.stop(plugin, true)
      return null
    })
    router.handle(EXT, "job", (input, ctx) => this.job(input, ctx))
    router.handle(EXT, "transform", (input) => this.transform(input))
    router.handle(EXT, "status", () =>
      [...this.slots.values()].map((s) => ({ plugin: s.plugin, facets: s.facets.map((f) => f.name) })),
    )
    const link: BuiltinLink = {
      call: (facet, method, input, opts) => this.session.call(facet, method, input, opts),
      stream: (facet, method, input, opts) => this.session.stream(facet, method, input, opts),
      session: () => this.session,
      stopping: this.stopping.signal,
      log: (level, message) => this.logTo("", level, message),
    }
    for (const b of this.builtins) router.add(b.handlers(link))
    router.fallback((input, ctx) => this.relayed(input, ctx))
    this.session = await Session.connect(conn, {
      schema: this.schema(),
      handlers: router,
      onGoAway: () => this.goAway(),
      log: (m) => this.log(`[host] ${m}`),
    })
    return this.session
  }

  private schema() {
    const facets: Facet[] = [extFacet(this.facetId(EXT))]
    for (const b of this.builtins) facets.push(...b.facets(this.facetId))
    for (const s of this.slots.values()) facets.push(...s.facets)
    return makeSchema("rookery-exthost", "1.0.0", facets)
  }

  /** Publishes the current facets, one update after another. */
  private publish(): Promise<void> {
    this.publishing = this.publishing
      .catch(() => {})
      .then(async () => {
        if (this.session?.isOpen) await this.session.updateSchema(this.schema())
      })
    return this.publishing
  }

  /** GoAway: end the long streams, so the session can drain. */
  private goAway() {
    this.stopping.abort()
    for (const slot of this.slots.values()) {
      for (const callId of slot.streams.keys())
        this.send(slot, { type: "cancel", callId, reason: "going_away" })
    }
  }

  private logTo(plugin: string, level: string, message: string) {
    if (!this.session?.isOpen) {
      this.log(`[${plugin || "host"}] ${level}: ${message}`)
      return
    }
    try {
      this.session.notify(EXTHOST, "log", { plugin, level, message })
    } catch {
      this.log(`[${plugin || "host"}] ${level}: ${message}`)
    }
  }

  // ---- plugins

  private send(slot: Slot, m: ToWorker) {
    slot.worker.postMessage(m)
  }

  private request(slot: Slot, m: (id: number) => ToWorker): Promise<any> {
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      slot.waiting.set(id, { resolve, reject })
      slot.worker.postMessage(m(id))
    })
  }

  async activate(input: { plugin: string; dir: string; manifest: string; token: string }) {
    const manifest = JSON.parse(input.manifest)
    if (this.slots.has(input.plugin)) await this.stop(input.plugin, false)
    if (!manifest?.host) return { facets: [] }
    const worker = new Worker(sibling("worker"), {
      workerData: { plugin: input.plugin, dir: input.dir, manifest } satisfies WorkerData,
    })
    const slot: Slot = {
      plugin: input.plugin,
      version: String(manifest.version ?? "0.0.0"),
      worker,
      token: input.token,
      waiting: new Map(),
      registrations: [],
      facets: [],
      invocations: new Map(),
      streams: new Map(),
      stopping: false,
    }
    this.slots.set(input.plugin, slot)
    worker.on("message", (m: FromWorker) => this.fromWorker(slot, m))
    worker.on("error", (e: Error) => this.logTo(slot.plugin, "error", `${e?.stack ?? e}`))
    worker.on("exit", (code) => this.exited(slot, code))
    try {
      slot.registrations = await this.request(slot, (id) => ({ type: "activate", id }))
    } catch (e) {
      await this.stop(input.plugin, false)
      throw toSparrow(e)
    }
    slot.facets = pluginFacets(slot.plugin, slot.version, slot.registrations, this.facetId)
    await this.publish()
    return { facets: slot.facets.map((f) => f.name) }
  }

  /** Stops a worker: with its cleanup first, or at once. */
  async stop(plugin: string, graceful: boolean) {
    const slot = this.slots.get(plugin)
    if (!slot) return
    slot.stopping = true
    if (graceful) {
      await Promise.race([
        this.request(slot, (id) => ({ type: "deactivate", id })).catch(() => {}),
        new Promise((r) => setTimeout(r, DEACTIVATE_GRACE_MS)),
      ])
    }
    this.slots.delete(plugin)
    this.fail(slot, new RookeryError("UNAVAILABLE", `the host half of ${plugin} was stopped`))
    await slot.worker.terminate()
    await this.publish().catch(() => {})
  }

  private fail(slot: Slot, e: RookeryError) {
    for (const w of slot.waiting.values()) w.reject(e)
    slot.waiting.clear()
  }

  private exited(slot: Slot, code: number) {
    if (slot.stopping || this.slots.get(slot.plugin) !== slot) return
    this.slots.delete(slot.plugin)
    const message = `the worker of ${slot.plugin} ended (code ${code})`
    this.fail(slot, new RookeryError("UNAVAILABLE", message))
    this.publish().catch(() => {})
    if (this.session?.isOpen) {
      try {
        this.session.notify(EXTHOST, "exited", { plugin: slot.plugin, message })
      } catch {}
    }
  }

  private registrationsChanged(slot: Slot) {
    slot.facets = pluginFacets(slot.plugin, slot.version, slot.registrations, this.facetId)
    this.publish().catch((e) => this.logTo(slot.plugin, "error", `cannot publish its facets: ${e}`))
  }

  private fromWorker(slot: Slot, m: FromWorker) {
    const settle = (id: number, error: ErrorBody | undefined, value: unknown) => {
      const w = slot.waiting.get(id)
      if (!w) return
      slot.waiting.delete(id)
      if (error) w.reject(new RookeryError(error.code, error.message, error.details))
      else w.resolve(value)
    }
    switch (m.type) {
      case "activated":
        return settle(m.id, undefined, m.registrations)
      case "failed":
        return settle(m.id, m.error, undefined)
      case "invoked":
        return settle(m.id, m.error, m.result ?? null)
      case "deactivated":
        return settle(m.id, undefined, null)
      case "call":
        this.callFor(slot, m.method, m.params).then(
          (result) => this.send(slot, { type: "result", id: m.id, result: result ?? null }),
          (e) => this.send(slot, { type: "result", id: m.id, error: RookeryError.from(e).toBody() }),
        )
        return
      case "registered":
        slot.registrations = [
          ...slot.registrations.filter(
            (r) => !(r.kind === m.registration.kind && r.key === m.registration.key),
          ),
          m.registration,
        ]
        return this.registrationsChanged(slot)
      case "unregistered":
        slot.registrations = slot.registrations.filter((r) => !(r.kind === m.kind && r.key === m.key))
        return this.registrationsChanged(slot)
      case "log":
        return this.logTo(slot.plugin, m.level, m.message)
    }
  }

  /** What a worker calls, with the token of the plugin or of the invocation it names. */
  private async callFor(slot: Slot, method: string, params: Record<string, any>): Promise<unknown> {
    const tokenOf = (callId: unknown) => {
      const t = typeof callId === "string" ? slot.invocations.get(callId) : undefined
      if (!t) throw new RookeryError("NOT_FOUND", `${slot.plugin} has no running call ${String(callId)}`)
      return t
    }
    switch (method) {
      case "host.data":
        return bridge(this.session, slot.plugin, tokenOf(params.callId), params.method, params.params ?? {})
      case "host.stream.item": {
        const ctx = slot.streams.get(params.callId)
        if (!ctx) throw new RookeryError("NOT_FOUND", `${slot.plugin} has no running stream ${params.callId}`)
        await ctx.send(toValue(params.item))
        return {}
      }
      case "host.job.progress": {
        const p = params.progress ?? {}
        await this.session.call(EXTHOST, "jobProgress", {
          token: tokenOf(params.callId),
          done: Math.max(0, Math.floor(Number(p.done ?? 0))),
          ...(p.total !== undefined ? { total: Math.max(0, Math.floor(Number(p.total))) } : {}),
          ...(p.message ? { note: String(p.message) } : {}),
        })
        return {}
      }
      case "host.job.log":
        await this.session.call(EXTHOST, "jobLog", {
          token: tokenOf(params.callId),
          level: String(params.level ?? "info"),
          text: String(params.text ?? ""),
        })
        return {}
      case "host.env":
      case "host.services.open":
      case "host.services.next":
      case "host.services.close":
        throw new RookeryError(
          "UNAVAILABLE",
          `${method} is not available to host halves in this version of Rookery`,
        )
    }
    return bridge(this.session, slot.plugin, slot.token, method, params)
  }

  /** Runs one invocation in a plugin's worker, with its token kept here for its calls. */
  private async invoke(
    slot: Slot,
    inv: Omit<Invoke, "plugin" | "ctx">,
    ctx: InvokeContext,
    token: string,
    call?: CallContext,
  ) {
    slot.invocations.set(ctx.callId, token)
    if (inv.stream && call) slot.streams.set(ctx.callId, call)
    const cancel = () =>
      this.send(slot, {
        type: "cancel",
        callId: ctx.callId,
        reason: call?.signal.reason?.code ?? "cancelled",
      })
    call?.signal.addEventListener("abort", cancel)
    try {
      return await this.request(slot, (id) => ({
        type: "invoke",
        id,
        invoke: { plugin: slot.plugin, ...inv, ctx },
      }))
    } catch (e) {
      throw toSparrow(e)
    } finally {
      call?.signal.removeEventListener("abort", cancel)
      slot.invocations.delete(ctx.callId)
      slot.streams.delete(ctx.callId)
    }
  }

  /** A call Go relayed to one of a plugin's facets. */
  private async relayed(input: unknown, ctx: CallContext): Promise<unknown> {
    const name = ctx.facet.name
    const rest = name.startsWith("rookery.p.") ? name.slice("rookery.p.".length) : ""
    const dot = rest.indexOf(".")
    const plugin = dot < 0 ? rest : rest.slice(0, dot)
    const service = dot < 0 ? "" : rest.slice(dot + 1)
    const slot = this.slots.get(plugin)
    if (!slot || slot.stopping)
      throw new SparrowError("unavailable", `the host half of ${plugin} does not run`)
    const token = metaText(ctx, TOKEN)
    if (!token)
      throw new SparrowError("permission_denied", "a call to a plugin carries the token Rookery gave it")
    const principal = metaText(ctx, PRINCIPAL)
    const invokeCtx: InvokeContext = {
      callId: crypto.randomUUID(),
      user: principal?.startsWith("user:") ? ({ id: principal.slice(5) } as any) : null,
      principal: principal?.startsWith("user:")
        ? ({ kind: "user", id: principal.slice(5) } as any)
        : ({ kind: "plugin", id: plugin } as any),
      space: null,
      deadline: ctx.deadline ?? Date.now() + DEFAULT_DEADLINE_MS,
    }
    const params = fromValue(input)
    const svc = serviceOf(ctx)
    if (service === "") {
      const kind = svc === "Commands" ? "command" : "rpc"
      return toValue(await this.invoke(slot, { kind, key: ctx.method.name, params }, invokeCtx, token, ctx))
    }
    const streaming = Array.isArray(ctx.method.output) && ctx.method.output[0] === 3
    const out = await this.invoke(
      slot,
      { kind: "service", key: service, params: { method: ctx.method.name, params }, stream: streaming },
      invokeCtx,
      token,
      ctx,
    )
    return streaming ? undefined : toValue(out)
  }

  /** rookery.ext Ext.job: one attempt of a plugin's job. */
  private async job(input: any, ctx: CallContext): Promise<unknown> {
    const slot = this.slots.get(input.plugin)
    if (!slot || slot.stopping)
      throw new SparrowError("unavailable", `the host half of ${input.plugin} does not run`)
    const invokeCtx: InvokeContext = {
      callId: crypto.randomUUID(),
      user: null,
      principal: { kind: "plugin", id: input.plugin } as any,
      space: null,
      deadline: ctx.deadline ?? Date.now() + 24 * 3600_000,
    }
    const result = await this.invoke(
      slot,
      {
        kind: "job",
        key: input.kind,
        params: {
          params: fromValue(input.params),
          job: {
            id: input.id,
            attempt: Number(input.attempt),
            maxAttempts: Number(input.maxAttempts),
            kind: input.kind,
            subject: input.subject ?? null,
          },
        },
      },
      invokeCtx,
      input.token,
      ctx,
    )
    return toValue(result)
  }

  /** rookery.ext Ext.transform: a migration's transform step, in a worker of its own. */
  async transform(t: TransformData & { token: string }): Promise<null> {
    const worker = new Worker(sibling("transform"), {
      workerData: {
        plugin: t.plugin,
        dir: t.dir,
        name: t.name,
        migration: t.migration,
      } satisfies TransformData,
    })
    try {
      await new Promise<void>((resolve, reject) => {
        worker.on("message", (m: TransformMessage) => {
          if (m.type === "done") resolve()
          else if (m.type === "failed") reject(toSparrow(new RookeryError(m.error.code, m.error.message)))
          else if (m.type === "call")
            bridge(this.session, t.plugin, t.token, m.method, m.params).then(
              (result) => worker.postMessage({ type: "result", id: m.id, result }),
              (e) => worker.postMessage({ type: "result", id: m.id, error: fromSparrow(e).toBody() }),
            )
          else if (m.type === "log") this.logTo(t.plugin, m.level, m.message)
        })
        worker.on("error", (e) => reject(toSparrow(e)))
        worker.on("exit", (code) =>
          reject(
            new SparrowError(
              "unavailable",
              `the transform step ${t.name} of ${t.plugin} ended (code ${code})`,
            ),
          ),
        )
      })
    } finally {
      await worker.terminate()
    }
    return null
  }

  plugins(): string[] {
    return [...this.slots.keys()]
  }

  /** The facet name of a plugin's service, for tests. */
  static facetName = pluginFacetName
}

function metaText(ctx: CallContext, key: string): string | undefined {
  const v = ctx.metadata.get(key)
  return typeof v === "string" ? v : undefined
}

function serviceOf(ctx: CallContext): string | undefined {
  for (const s of ctx.facet.services) if (s.methods.some((m) => m.id === ctx.method.id)) return s.name
  return undefined
}
