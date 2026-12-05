// Typed clients of the shared facets, from the generated descriptors. rk.api.secrets.get(key)
// calls Secrets.get on rookery.secrets with the codec's representation of the generated types; a
// method that streams its output is an AsyncIterable of its items. Methods whose input streams
// (client streams and bidirectional calls) are not offered to server halves. Of a facet the pipe
// serves only a view of, such as rookery.hosts, the client has only the view's methods.
import { descriptors, type Interfaces, type MethodKind } from "./generated"

/** Options of one call. */
export interface CallOptions {
  /** Ends the call. */
  signal?: AbortSignal
  /** How long it may take. */
  timeoutMs?: number
}

type Bare<K> = K extends `${string}.${infer M}` ? M : never

type ClientOf<M> = {
  [K in keyof M as M[K] extends { kind: "unary" | "serverStream" } ? Bare<K> : never]: M[K] extends {
    input: infer I
    output: infer O
    kind: infer Kind
  }
    ? Kind extends "unary"
      ? (input: I, opts?: CallOptions) => Promise<O>
      : (input: I, opts?: CallOptions) => AsyncIterable<O>
    : never
}

type Published = Exclude<keyof Interfaces, "rookery.ext" | "rookery.exthost">
type Short<N> = N extends `rookery.${infer R}` ? R : never

/**
 * The facets the pipe serves a read-only view of, with the methods of the view: rookery.hosts for
 * plugins whose manifest asks for hosts:view (interfaces.PipeViews).
 */
const views = {
  "rookery.hosts": ["Hosts.list", "Hosts.get", "Hosts.getByName", "Hosts.watch"],
} as const satisfies { [N in Published]?: readonly (keyof Interfaces[N])[] }
type Views = typeof views

type Served<N extends Published> = N extends keyof Views
  ? Pick<Interfaces[N], Views[N][number]>
  : Interfaces[N]

/**
 * A client of every shared facet the pipe serves, by the interface's name without "rookery.". hosts is the
 * read-only view of rookery.hosts: list, get, getByName and watch, which need hosts:view.
 */
export type Api = { [N in Published as Short<N>]: ClientOf<Served<N>> }

/** What carries a call: the facet, "Service.method", its input, and how it is called. */
export interface Caller {
  unary(facet: string, method: string, input: unknown, opts?: CallOptions): Promise<unknown>
  stream(facet: string, method: string, input: unknown, opts?: CallOptions): AsyncIterable<unknown>
}

/** The Api over a Caller. */
export function makeApi(caller: Caller): Api {
  const api: Record<string, Record<string, unknown>> = {}
  for (const d of Object.values(descriptors)) {
    if (d.facet) continue
    const client: Record<string, unknown> = {}
    const view: readonly string[] | undefined = (views as Record<string, readonly string[]>)[d.name]
    for (const [full, m] of Object.entries(d.methods) as [string, { kind: MethodKind }][]) {
      if (view && !view.includes(full)) continue
      const bare = full.slice(full.indexOf(".") + 1)
      if (m.kind === "unary")
        client[bare] = (input: unknown, opts?: CallOptions) => caller.unary(d.name, full, input, opts)
      else if (m.kind === "serverStream")
        client[bare] = (input: unknown, opts?: CallOptions) => caller.stream(d.name, full, input, opts)
    }
    api[d.name.slice("rookery.".length)] = Object.freeze(client)
  }
  return Object.freeze(api) as unknown as Api
}
