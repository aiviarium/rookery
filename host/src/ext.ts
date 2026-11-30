// The extension host's main thread: one Sparrow session with rookery serve, on the pipe binding. Go
// started this process, so Go is the server and the host the client (core 4.7). The host publishes
// rookery.ext, the facets of every active plugin and those of the built-ins; each plugin's server
// half runs in a worker of its own, which reaches the session only through this thread.
//
// Who a call acts for: Go gives each plugin a token when it activates it, and a fresh token with
// every call it relays to the plugin or job it runs. The tokens stay on this thread; a worker names
// a relayed call by its local call id, and this thread stamps the matching token on what the worker
// calls. Go reads the plugin and the person from the token alone, so a worker cannot speak for
// another plugin or another person. Workers share this process, so they are not a sandbox against a
// plugin that means harm: they keep a plugin's mistakes from reaching others.
import { Worker } from "node:worker_threads"
import {
  type CallContext,
  type Conn,
  type Facet,
  makeSchema,
  Router,
  Session,
  SparrowError,
  schema,
} from "@aiviarium/sparrow"
import { ERROR_DETAIL_TYPE, type ErrorBody, RookeryError } from "@rookery/sdk/errors"
import { descriptors, type ext } from "@rookery/sdk/generated"
import type { Builtin, BuiltinLink } from "./builtins"
import { bodyOf, errorOf } from "./port"
import type { FromWorker, LogLevel, MigrateDataData, ToWorker, WorkerCall, WorkerData } from "./protocol"

/** The metadata key of the token Go issued: it names the plugin, and the person a call serves. */
export const TOKEN = "rookery.token"
/** The metadata key of the person a relayed call serves, user:<sub>. */
export const PRINCIPAL = "rookery.principal"
/** The space a relayed call is made in, which Go checked the caller may view. */
export const SPACE = "rookery.space"
export const EXT = "rookery.ext"
export const EXTHOST = "rookery.exthost"

/** What a worker may call of rookery.exthost; the rest are the host's own. */
const WORKER_EXTHOST = new Set([
  "ExtHost.handle",
  "ExtHost.unhandle",
  "ExtHost.jobProgress",
  "ExtHost.jobLog",
  "ExtHost.alter",
])

/** A module beside this one: its source when the host runs from source, its bundle in `dist/`. */
function sibling(name: string): URL {
  return new URL(import.meta.url.endsWith(".ts") ? `./${name}.ts` : `./${name}.js`, import.meta.url)
}

const DEACTIVATE_GRACE_MS = 3000

/** rookery.ext as conform.Facet makes it, with the facet ID id. */
export function extFacet(id: number): Facet {
  const b64 = descriptors[EXT].facet!
  const f = schema.decodeFacet(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)))
  return { ...f, id }
}

/** A RookeryError, or anything thrown, as the SparrowError a handler throws. */
export function toSparrow(e: unknown): SparrowError {
  if (e instanceof SparrowError) return e
  const r = RookeryError.from(e)
  return new SparrowError(
    r.code,
    r.message,
    r.detail ? { type: ERROR_DETAIL_TYPE, value: r.detail } : undefined,
  )
}

interface Waiting {
  resolve: (v: unknown) => void
  reject: (e: RookeryError) => void
}

interface Slot {
  plugin: string
  worker: Worker
  token: string
  waiting: Map<number, Waiting>
  facets: Facet[]
  /** Tokens of the relayed calls and jobs running, by local call id. */
  tokens: Map<string, string>
  /** The relayed calls whose output streams, by local call id. */
  streams: Map<string, CallContext>
  /** The worker's own calls, by its id, to end them. */
  calls: Map<number, AbortController>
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
    router.handle(EXT, "activate", (input: ext.Activate) => this.activate(input))
    router.handle(EXT, "deactivate", async (plugin: string) => {
      await this.stop(plugin, true)
      return null
    })
    router.handle(EXT, "job", (input: ext.JobCall, ctx) => this.job(input, ctx))
    router.handle(EXT, "migrateData", (input: ext.MigrateData) => this.migrateData(input))
    router.handle(EXT, "status", (): ext.PluginState[] =>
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

  private logTo(plugin: string, level: LogLevel, message: string) {
    const fallback = () => this.log(`[${plugin || "host"}] ${level}: ${message}`)
    if (!this.session?.isOpen) return fallback()
    try {
      this.session.notify(EXTHOST, "ExtHost.log", { plugin, level, message })
    } catch {
      fallback()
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

  /** The facets a worker declared, with their IDs; each must be the plugin's. */
  private facetsOf(slot: Slot, declared: Facet[]): Facet[] {
    const main = `rookery.p.${slot.plugin}`
    return declared.map((f) => {
      if (f.name !== main && !f.name.startsWith(`${main}.`))
        throw new RookeryError("invalid_argument", `${slot.plugin} may not publish facet ${f.name}`)
      const out = { ...f, id: this.facetId(f.name) }
      schema.validateFacet(out)
      return out
    })
  }

  async activate(input: ext.Activate): Promise<ext.Activated> {
    const manifest = JSON.parse(input.manifest)
    if (this.slots.has(input.plugin)) await this.stop(input.plugin, false)
    if (!manifest?.entry?.server) return { facets: [] }
    const worker = new Worker(sibling("worker"), {
      workerData: { plugin: input.plugin, dir: input.dir, manifest } satisfies WorkerData,
    })
    const slot: Slot = {
      plugin: input.plugin,
      worker,
      token: input.token,
      waiting: new Map(),
      facets: [],
      tokens: new Map(),
      streams: new Map(),
      calls: new Map(),
      stopping: false,
    }
    this.slots.set(input.plugin, slot)
    worker.on("message", (m: FromWorker) => this.fromWorker(slot, m))
    worker.on("error", (e: Error) => this.logTo(slot.plugin, "error", `${e?.stack ?? e}`))
    worker.on("exit", (code) => this.exited(slot, code))
    try {
      slot.facets = this.facetsOf(slot, await this.request(slot, (id) => ({ type: "activate", id })))
    } catch (e) {
      await this.stop(input.plugin, false)
      throw toSparrow(e)
    }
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
    this.fail(slot, new RookeryError("unavailable", `the server half of ${plugin} was stopped`))
    await slot.worker.terminate()
    await this.publish().catch(() => {})
  }

  private fail(slot: Slot, e: RookeryError) {
    for (const w of slot.waiting.values()) w.reject(e)
    slot.waiting.clear()
    for (const ac of slot.calls.values()) ac.abort()
    slot.calls.clear()
  }

  private exited(slot: Slot, code: number) {
    if (slot.stopping || this.slots.get(slot.plugin) !== slot) return
    this.slots.delete(slot.plugin)
    const message = `the worker of ${slot.plugin} ended (code ${code})`
    this.fail(slot, new RookeryError("unavailable", message))
    this.publish().catch(() => {})
    if (this.session?.isOpen) {
      try {
        this.session.notify(EXTHOST, "ExtHost.exited", { plugin: slot.plugin, message })
      } catch {}
    }
  }

  private fromWorker(slot: Slot, m: FromWorker) {
    const settle = (id: number, error: ErrorBody | undefined, value: unknown) => {
      const w = slot.waiting.get(id)
      if (!w) return
      slot.waiting.delete(id)
      if (error) w.reject(errorOf(error))
      else w.resolve(value)
    }
    switch (m.type) {
      case "activated":
        return settle(m.id, undefined, m.facets)
      case "done":
        return settle(m.id, m.error, m.result ?? null)
      case "call":
        return this.callFor(slot, m)
      case "close":
        slot.calls.get(m.id)?.abort()
        return
      case "facets":
        try {
          slot.facets = this.facetsOf(slot, m.facets)
        } catch (e) {
          this.logTo(slot.plugin, "error", `cannot publish its facets: ${RookeryError.from(e).message}`)
          return
        }
        this.publish().catch((e) => this.logTo(slot.plugin, "error", `cannot publish its facets: ${e}`))
        return
      case "log":
        return this.logTo(slot.plugin, m.level, m.message)
    }
  }

  /** A call a worker makes, with the token of the plugin or of the relayed call it names. */
  private async callFor(slot: Slot, m: WorkerCall) {
    const answer = (result: unknown) => this.send(slot, { type: "result", id: m.id, result: result ?? null })
    const refuse = (e: unknown) => this.send(slot, { type: "result", id: m.id, error: bodyOf(e) })
    if (m.op === "emit") {
      const ctx = slot.streams.get(m.callId)
      if (!ctx)
        return refuse(new RookeryError("not_found", `${slot.plugin} has no running stream ${m.callId}`))
      return ctx.send(m.item).then(answer, refuse)
    }
    const token = m.as === undefined ? slot.token : slot.tokens.get(m.as)
    if (!token) return refuse(new RookeryError("not_found", `${slot.plugin} has no running call ${m.as}`))
    if (m.facet === EXT || (m.facet === EXTHOST && !WORKER_EXTHOST.has(m.method)))
      return refuse(new RookeryError("permission_denied", `a plugin does not call ${m.facet} ${m.method}`))
    const ac = new AbortController()
    slot.calls.set(m.id, ac)
    const opts = {
      metadata: { [TOKEN]: token },
      signal: ac.signal,
      ...(m.timeoutMs !== undefined ? { timeoutMs: m.timeoutMs } : {}),
    }
    try {
      if (m.op === "unary") {
        answer(await this.session.call(m.facet, m.method, m.input, opts))
        return
      }
      for await (const item of this.session.stream(m.facet, m.method, m.input, opts)) {
        if (ac.signal.aborted) break
        this.send(slot, { type: "item", id: m.id, item })
      }
      this.send(slot, { type: "end", id: m.id })
    } catch (e) {
      if (m.op === "unary") refuse(e)
      else this.send(slot, { type: "end", id: m.id, error: bodyOf(e) })
    } finally {
      slot.calls.delete(m.id)
    }
  }

  /** Runs a relayed call or a job in a plugin's worker, with its token kept here for its calls. */
  private async run(
    slot: Slot,
    callId: string,
    token: string,
    call: CallContext,
    stream: boolean,
    m: (id: number) => ToWorker,
  ) {
    slot.tokens.set(callId, token)
    if (stream) slot.streams.set(callId, call)
    const cancel = () =>
      this.send(slot, { type: "cancel", callId, reason: String(call.signal.reason?.code ?? "cancelled") })
    call.signal.addEventListener("abort", cancel)
    try {
      return await this.request(slot, m)
    } catch (e) {
      throw toSparrow(e)
    } finally {
      call.signal.removeEventListener("abort", cancel)
      slot.tokens.delete(callId)
      slot.streams.delete(callId)
    }
  }

  private running(plugin: string): Slot {
    const slot = this.slots.get(plugin)
    if (!slot || slot.stopping)
      throw new SparrowError("unavailable", `the server half of ${plugin} does not run`)
    return slot
  }

  /** A call Go relayed to one of a plugin's facets. */
  private async relayed(input: unknown, ctx: CallContext): Promise<unknown> {
    const name = ctx.facet.name
    const rest = name.startsWith("rookery.p.") ? name.slice("rookery.p.".length) : ""
    const slot = this.running(rest.split(".")[0] ?? "")
    const token = metaText(ctx, TOKEN)
    if (!token)
      throw new SparrowError("permission_denied", "a call to a plugin carries the token Rookery gave it")
    const principal = metaText(ctx, PRINCIPAL) ?? `plugin:${slot.plugin}`
    const space = metaText(ctx, SPACE)
    const callId = crypto.randomUUID()
    const stream = schema.isStream(ctx.method.output)
    const out = await this.run(slot, callId, token, ctx, stream, (id) => ({
      type: "invoke",
      id,
      invocation: {
        callId,
        facet: name,
        method: ctx.method.name,
        input,
        principal,
        ...(space ? { space } : {}),
        ...(ctx.deadline !== undefined ? { deadline: ctx.deadline } : {}),
      },
      stream,
    }))
    return stream ? undefined : out
  }

  /** Ext.job: one attempt of a plugin's job. */
  private job(input: ext.JobCall, ctx: CallContext): Promise<unknown> {
    const slot = this.running(input.plugin)
    const callId = crypto.randomUUID()
    return this.run(slot, callId, input.token, ctx, false, (id) => ({
      type: "job",
      id,
      job: {
        callId,
        kind: input.kind,
        id: input.id,
        attempt: Number(input.attempt),
        maxAttempts: Number(input.maxAttempts),
        subject: input.subject ?? null,
        params: input.params,
        ...(ctx.deadline !== undefined ? { deadline: ctx.deadline } : {}),
      },
    }))
  }

  /** Ext.migrateData: an upgrade's run of plugin.ts's migrateData, in a worker of its own. */
  async migrateData(t: ext.MigrateData): Promise<null> {
    const worker = new Worker(sibling("migrate-data"), {
      workerData: {
        plugin: t.plugin,
        dir: t.dir,
        entry: t.entry,
        from: t.from,
      } satisfies MigrateDataData,
    })
    const slot: Slot = {
      plugin: t.plugin,
      worker,
      token: t.token,
      waiting: new Map(),
      facets: [],
      tokens: new Map(),
      streams: new Map(),
      calls: new Map(),
      stopping: false,
    }
    try {
      await new Promise<void>((resolve, reject) => {
        worker.on("message", (m: FromWorker) => {
          if (m.type === "done") {
            if (m.error) reject(toSparrow(errorOf(m.error)))
            else resolve()
          } else if (m.type === "call") this.callFor(slot, m)
          else if (m.type === "close") slot.calls.get(m.id)?.abort()
          else if (m.type === "log") this.logTo(t.plugin, m.level, m.message)
        })
        worker.on("error", (e) => reject(toSparrow(e)))
        worker.on("exit", (code) =>
          reject(new SparrowError("unavailable", `the migrateData of ${t.plugin} ended (code ${code})`)),
        )
      })
    } finally {
      this.fail(slot, new RookeryError("unavailable", "migrateData ended"))
      await worker.terminate()
    }
    return null
  }

  plugins(): string[] {
    return [...this.slots.keys()]
  }
}

function metaText(ctx: CallContext, key: string): string | undefined {
  const v = ctx.metadata.get(key)
  return typeof v === "string" ? v : undefined
}
