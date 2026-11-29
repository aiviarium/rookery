import type { ErrorCode } from "./ErrorCode";

/**
 * `error.data` of a JSON-RPC error.
 */
export type ErrorData = { code: ErrorCode, details?: unknown, };
