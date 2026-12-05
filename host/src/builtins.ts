// Built-in host halves: parts of Rookery itself that run in the extension host because they need
// JavaScript, such as the documents' Yjs replica. Each publishes its own facets on the pipe session,
// which rookery serve uses (and may republish), and calls Go's facets back through its link.
import type { CallOptions, ClientCall, Facet, HandlerMap, Session } from "@aiviarium/sparrow"

/** What a built-in reaches of the pipe session. */
export interface BuiltinLink {
  /** A unary call of a facet Go serves on the pipe session. */
  call(facet: string, method: string, input?: unknown, opts?: CallOptions): Promise<unknown>
  /** A streaming call of a facet Go serves. */
  stream(facet: string, method: string, input?: unknown, opts?: CallOptions): ClientCall
  /** The session, for what call and stream do not cover. */
  session(): Session
  /** Aborted when Go sends GoAway: long streams end, after their pending writes. */
  readonly stopping: AbortSignal
  log(level: "debug" | "info" | "warn" | "error", message: string): void
}

/** One built-in host half. */
export interface Builtin {
  name: string
  /** Its facets, each with the facet ID id(name) gives. */
  facets(id: (name: string) => number): Facet[]
  /** Its handlers, by facet name and method. */
  handlers(link: BuiltinLink): HandlerMap
}

/**
 * The built-ins this host runs. A part adds its entry here. The documents' Yjs replica (documents/) is not
 * registered: Rookery serves no documents, and the platform's parts return with Magpie (mono#136), which
 * brings it back.
 */
export const builtins: Builtin[] = []
