// How the console calls Rookery: by facet and method name, through the session the client host holds. Facets
// reached through a federating hub carry its peer prefix (`<peer>/rookery.hosts`, core 10.8); the console names
// them without it and adds the prefix its own facet has.

import type { Facet } from "@aiviarium/sparrow"
import type { ModuleHost } from "@aiviarium/sparrow-client"

/** Core status codes the console tells apart (core section 8). */
export const Code = {
  cancelled: 1,
  invalidArgument: 3,
  deadlineExceeded: 4,
  notFound: 5,
  alreadyExists: 6,
  aborted: 10,
  permissionDenied: 7,
  failedPrecondition: 9,
  unimplemented: 12,
  unavailable: 14,
  unauthenticated: 16,
} as const

/** A call in flight: its output items, its byte tokens and its result. */
export interface Call extends AsyncIterable<unknown> {
  result(): Promise<unknown>
  bytes(token: number): Promise<Uint8Array>
  /** An output byte token's data chunk by chunk, as it comes. */
  byteChunks(token: number): AsyncIterable<Uint8Array>
  sendBytes(token: number, data: Uint8Array, fin?: boolean): Promise<void>
  cancel(): void
}

export interface CallOptions {
  timeoutMs?: number
  signal?: AbortSignal
}

/** What the console needs from a session. Tests give it a fake. */
export interface Rpc {
  call(facet: string, method: string, input?: unknown, opts?: CallOptions): Promise<unknown>
  open(facet: string, method: string, input?: unknown, opts?: CallOptions): Call
  /** Whether the hub offers a facet to this session. */
  has(facet: string): boolean
  /** The facets the session sees, without the peer prefix. */
  facets(): string[]
  /** A facet's schema as the hub gave it, or undefined. */
  schema(facet: string): Facet | undefined
  /** Calls cb when the facets change or the connection comes back. */
  onChange(cb: () => void): () => void
  /**
   * Makes a space the current one while a page of it is open: calls to plugins carry it (rookery.space), so a
   * plugin's ctx.space and ctx.settings are that space's. The result leaves it again.
   */
  enterSpace?(id: string): () => void
}

/** The request metadata key of the current space (platform/exthost SpaceKey). */
export const SPACE_KEY = "rookery.space"

/** An error as the console shows it: a status code and what to tell the person. */
export class RpcError extends Error {
  constructor(
    readonly code: number,
    message: string,
    readonly details?: unknown,
  ) {
    super(message)
    this.name = "RpcError"
  }
}

/** Every call gets a deadline, so a page never waits forever (implementer rules: nothing stalls). */
export const DEFAULT_TIMEOUT_MS = 20_000

export function asRpcError(e: unknown): RpcError {
  if (e instanceof RpcError) return e
  const o = e as { status?: unknown; message?: unknown; rawMessage?: unknown; details?: unknown }
  const code = typeof o?.status === "number" ? o.status : 2
  // A Sparrow error's message starts "sparrow: <code>: "; people get the peer's own words.
  const msg =
    typeof o?.rawMessage === "string" && o.rawMessage
      ? o.rawMessage
      : typeof o?.message === "string" && o.message
        ? o.message
        : String(e)
  return new RpcError(code, msg, o?.details)
}

/** What to tell a person about an error, with the next step where there is one. */
export function describe(e: unknown): string {
  const err = asRpcError(e)
  const detail = err.details as { variant?: string; value?: { message?: string; fix?: string } } | undefined
  const fix = detail?.value?.fix
  let text = err.message
  switch (err.code) {
    case Code.permissionDenied:
      text = `You may not do this: ${err.message}`
      break
    case Code.unimplemented:
      text = `This server does not offer it yet: ${err.message}`
      break
    case Code.unavailable:
      text = `Not reachable right now: ${err.message}`
      break
    case Code.deadlineExceeded:
      text = `No answer in time: ${err.message}`
      break
  }
  return fix ? `${text} (${fix})` : text
}

/** The peer prefix of a facet name ("peer/" or ""). */
export function prefixOf(facet: string): string {
  const i = facet.indexOf("/")
  return i < 0 ? "" : facet.slice(0, i + 1)
}

/** An Rpc on the client host's session, for the module whose facet is `host.module.facet`. */
export function hostRpc(host: ModuleHost): Rpc {
  const prefix = prefixOf(host.module.facet)
  const session = () => {
    const s = host.session
    if (!s) throw new RpcError(Code.unavailable, "not connected to the hub")
    return s
  }
  // The latest page of a space to open wins; leaving an older one keeps it.
  let space: { id: string } | undefined
  const metadata = (facet: string) => (space && facet.startsWith("rookery.p.") ? { [SPACE_KEY]: space.id } : undefined)
  const withDefaults = (facet: string, opts?: CallOptions) => ({
    timeoutMs: opts?.timeoutMs ?? DEFAULT_TIMEOUT_MS,
    signal: opts?.signal,
    metadata: metadata(facet),
  })
  return {
    async call(facet, method, input, opts) {
      try {
        return await session().call(prefix + facet, method, input, withDefaults(facet, opts))
      } catch (e) {
        throw asRpcError(e)
      }
    },
    open(facet, method, input, opts) {
      // Streams run as long as the caller reads them; only a deadline the caller asks for applies.
      return session().open(prefix + facet, method, input, {
        signal: opts?.signal,
        timeoutMs: opts?.timeoutMs,
        metadata: metadata(facet),
      }) as Call
    },
    enterSpace(id) {
      const mine = { id }
      space = mine
      return () => {
        if (space === mine) space = undefined
      }
    },
    has(facet) {
      return host.facet(prefix + facet) !== undefined
    },
    schema(facet) {
      return host.facet(prefix + facet)
    },
    facets() {
      return host
        .facets()
        .map((f) => f.name)
        .filter((n) => n.startsWith(prefix))
        .map((n) => n.slice(prefix.length))
    },
    onChange(cb) {
      const a = host.onSchemaChange(() => cb())
      const b = host.onConnectionChange(() => cb())
      return () => {
        a()
        b()
      }
    },
  }
}
