// Messages between the host's main thread and a plugin's worker (postMessage, so Dates, Uint8Arrays
// and bigints cross as they are). What the host and rookery serve say to each other is rookery.ext
// and rookery.exthost in interfaces/exthost.go.
import type { schema } from "@aiviarium/sparrow"
import type { ErrorBody } from "@rookery/sdk/errors"
import type { Invocation, JobAttempt } from "@rookery/sdk/runtime/host"

export type LogLevel = "debug" | "info" | "warn" | "error"

/** What the main thread sends a worker. */
export type ToWorker =
  /** A child process gets its plugin's data before it activates. */
  | { type: "start"; data: WorkerData }
  | { type: "activate"; id: number }
  | { type: "invoke"; id: number; invocation: Invocation; stream: boolean }
  | { type: "job"; id: number; job: JobAttempt }
  | { type: "cancel"; callId: string; reason?: string }
  | { type: "deactivate"; id: number }
  // Answers to the worker's calls.
  | { type: "result"; id: number; result?: unknown; error?: ErrorBody }
  | { type: "item"; id: number; item: unknown }
  | { type: "end"; id: number; error?: ErrorBody }

/** A call a worker makes, as the plugin (as absent) or for the relayed call or job as names. */
export type WorkerCall =
  | {
      type: "call"
      id: number
      op: "unary" | "stream"
      as?: string
      /** The built-in documents' token, present only on its calls. */
      token?: string
      facet: string
      method: string
      input: unknown
      timeoutMs?: number
    }
  /** An item of the stream a relayed call answers; the result comes once it is sent. */
  | { type: "call"; id: number; op: "emit"; callId: string; item: unknown }

/** What a worker sends the main thread. */
export type FromWorker =
  | { type: "activated"; id: number; facets: schema.Facet[] }
  | { type: "done"; id: number; result?: unknown; error?: ErrorBody }
  | WorkerCall
  /** Ends a call or stream the worker made. */
  | { type: "close"; id: number }
  | { type: "facets"; facets: schema.Facet[] }
  | { type: "log"; level: LogLevel; message: string }

/** What a plugin's worker is started with. */
export interface WorkerData {
  plugin: string
  dir: string
  manifest: Record<string, any>
  /** Only the built-in documents worker gets the token for its table. */
  token?: string
}

/** JSON lines need an explicit escape for bytes, which postMessage carries as they are. */
export function encodeMessage(m: unknown): string {
  return JSON.stringify(m, (_key, value) =>
    value instanceof Uint8Array ? { __bytes: Buffer.from(value).toString("base64") } : value,
  )
}

export function decodeMessage(line: string): any {
  return JSON.parse(line, (_key, value) =>
    value && typeof value === "object" && typeof value.__bytes === "string"
      ? new Uint8Array(Buffer.from(value.__bytes, "base64"))
      : value,
  )
}

/** What the sandbox's worker gets: the method, its input as decoded, and the bundle of plugin.ts. */
export interface SandboxData {
  method: string
  input: unknown
  code: string
}

/** What the sandbox's worker answers. */
export type SandboxReply = { result: unknown } | { error: string }
