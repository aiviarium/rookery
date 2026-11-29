// Errors are Sparrow statuses (core 8) by name, with the core library's typed ErrorDetail. A handler
// throws new RookeryError("not_found", ...); the caller receives the same status and detail, on
// the pipe and through the hub alike.
import type { ErrorDetail, Status } from "./generated"

export type { ErrorDetail, Status }

const STATUSES = new Set<string>([
  "ok",
  "cancelled",
  "unknown",
  "invalid_argument",
  "deadline_exceeded",
  "not_found",
  "already_exists",
  "permission_denied",
  "resource_exhausted",
  "failed_precondition",
  "aborted",
  "out_of_range",
  "unimplemented",
  "internal",
  "unavailable",
  "data_loss",
  "unauthenticated",
  "protocol_error",
  "schema_mismatch",
  "unsupported_version",
  "not_ready",
  "going_away",
  "message_too_large",
] satisfies Status[])

/** The core type ID of ErrorDetail, which Error.details carries as the dynamic value [82, detail]. */
export const ERROR_DETAIL_TYPE = 82

export function isStatus(v: unknown): v is Status {
  return typeof v === "string" && STATUSES.has(v)
}

/** An error as it crosses a worker's message port. */
export interface ErrorBody {
  code: Status
  message: string
  detail?: ErrorDetail
}

/** A failed call: its status, message and typed detail. */
export class RookeryError extends Error {
  readonly code: Status
  readonly detail?: ErrorDetail

  constructor(code: Status, message: string, detail?: ErrorDetail) {
    super(message)
    this.name = "RookeryError"
    this.code = code
    if (detail !== undefined) this.detail = detail
  }

  toBody(): ErrorBody {
    return this.detail === undefined
      ? { code: this.code, message: this.message }
      : { code: this.code, message: this.message, detail: this.detail }
  }

  /**
   * Anything thrown, as a RookeryError: a SparrowError keeps its status and an ErrorDetail in its
   * details, an abort is cancelled or deadline_exceeded, anything else is internal.
   */
  static from(e: unknown): RookeryError {
    if (e instanceof RookeryError) return e
    if (e && typeof e === "object") {
      const o = e as {
        code?: unknown
        message?: unknown
        rawMessage?: unknown
        details?: unknown
        detail?: unknown
        name?: unknown
      }
      const message =
        typeof o.rawMessage === "string"
          ? o.rawMessage
          : typeof o.message === "string"
            ? o.message
            : String(e)
      if (isStatus(o.code)) return new RookeryError(o.code, message, detailOf(o.detail ?? o.details))
      if (o.name === "TimeoutError") return new RookeryError("deadline_exceeded", message)
      if (o.name === "AbortError") return new RookeryError("cancelled", message)
      return new RookeryError("internal", message)
    }
    return new RookeryError("internal", String(e))
  }
}

/** An ErrorDetail from what a SparrowError's details hold: { type: 82, value } or the detail itself. */
function detailOf(d: unknown): ErrorDetail | undefined {
  if (!d || typeof d !== "object") return undefined
  const o = d as { type?: unknown; typeName?: unknown; value?: unknown; variant?: unknown }
  if (o.type === ERROR_DETAIL_TYPE || o.typeName === "ErrorDetail") return detailOf(o.value)
  if (typeof o.variant === "string") return d as ErrorDetail
  return undefined
}
