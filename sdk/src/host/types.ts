// What a plugin's server half sees: rk, given to defineServer's function, and ctx, given to each
// call of its facets' methods.
import type { Api } from "../api"
import type { Level, Type } from "../facet"
import type { Disposable } from "../types"

export type LogLevel = "debug" | "info" | "warn" | "error"

export interface Logger {
  debug(...args: unknown[]): void
  info(...args: unknown[]): void
  warn(...args: unknown[]): void
  error(...args: unknown[]): void
}

/** One call of a method of the plugin's facets. */
export interface Ctx {
  /** The call, while it runs. */
  readonly callId: string
  /** Whom the call serves: user:<id>, or plugin:<id> for a call that serves no person. */
  readonly principal: string
  /** The person, or null. */
  readonly user: string | null
  /** The space the call is made in, which the caller may view: the console's current project, or null. */
  readonly space: string | null
  /** Aborted when the caller cancels or the deadline passes. */
  readonly signal: AbortSignal
  /** Rookery's shared facets (jobs, secrets, audit) and the hosts view, acting for the person the call serves. */
  readonly api: Api
}

/** How a method is declared. */
export interface MethodSpec<I, O> {
  input: Type<I>
  output: Type<O>
  /** use (the default), or manage: only those who manage rookery.* may call it. */
  level?: Level
  doc?: string
  idempotent?: boolean
}

/** Declares the methods of one facet. */
export interface FacetBuilder {
  /** A method with one input and one output. */
  method<I, O>(
    name: string,
    spec: MethodSpec<I, O>,
    run: (ctx: Ctx, input: I) => O | Promise<O>,
  ): FacetBuilder
  /** A method that answers with a stream of items. */
  stream<I, O>(
    name: string,
    spec: MethodSpec<I, O>,
    run: (ctx: Ctx, input: I) => AsyncIterable<O> | Iterable<O>,
  ): FacetBuilder
}

export interface FacetOptions {
  /** The service's name; by default the facet's, such as Ticker for "ticker". */
  service?: string
}

/** How a step of a job stands. */
export type StepState = "pending" | "running" | "succeeded" | "failed" | "skipped"

/** A named part of a job's attempt. Rookery numbers it in the attempt. */
export interface Step {
  /** Its id, stable within the attempt. */
  id: string
  /** Its name, for people. */
  name: string
  /** Where it is. */
  state: StepState
  /** One line about it, the cause first when it failed. */
  summary?: string
  /** When it started. */
  startedAt?: Date
  /** When it ended. */
  endedAt?: Date
}

/** One attempt of a job. */
export interface Job {
  readonly id: string
  readonly kind: string
  readonly attempt: number
  readonly maxAttempts: number
  readonly subject: string | null
  /** Aborted when the job is cancelled or its attempt times out. */
  readonly signal: AbortSignal
  progress(done: number, total?: number, note?: string): Promise<void>
  /** Reports a step of the attempt, replacing one with the same id. */
  step(step: Step): Promise<void>
  log(text: string, level?: LogLevel): Promise<void>
}

export interface JobOptions {
  /** How many attempts a job gets by default. 3 when absent. */
  maxAttempts?: number
  /** How long one attempt may run. An hour when absent, at most a day. */
  timeoutMs?: number
}

export type JobRun = (job: Job, params: Record<string, unknown>) => unknown

export interface Jobs {
  /** Runs the jobs of a kind, <plugin>.<name>, here until it is disposed or the plugin stops. */
  handle(kind: string, run: JobRun): Disposable
  handle(kind: string, options: JobOptions, run: JobRun): Disposable
  /** Enqueues a job, as the plugin. */
  enqueue(
    kind: string,
    params?: Record<string, unknown>,
    opts?: { subject?: string; idempotencyKey?: string; runAt?: Date; maxAttempts?: number },
  ): Promise<{ id: string }>
}

/** The server half's view of Rookery. Its calls act as the plugin, serving no person. */
export interface Rookery {
  /** The plugin's id. */
  readonly id: string
  /** Its plugin.json. */
  readonly manifest: Record<string, any>
  readonly log: Logger
  /** Rookery's shared facets and the hosts view, as the plugin. */
  readonly api: Api
  readonly jobs: Jobs
  /**
   * Publishes a facet of methods: "" is rookery.p.<plugin>, a name is rookery.p.<plugin>.<name>.
   * Declared while the plugin activates, it is published with it; later, at once.
   */
  facet(name: string, build: (f: FacetBuilder) => void, opts?: FacetOptions): Disposable
  /** Runs when the plugin stops, last registered first. */
  onDispose(fn: () => unknown): void
}

export interface HostPlugin {
  readonly __rookery: "host"
  readonly activate: (rk: Rookery) => unknown
}

export function isHostPlugin(v: unknown): v is HostPlugin {
  return (
    !!v &&
    typeof v === "object" &&
    (v as HostPlugin).__rookery === "host" &&
    typeof (v as HostPlugin).activate === "function"
  )
}
