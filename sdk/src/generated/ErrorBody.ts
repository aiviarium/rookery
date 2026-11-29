import type { ErrorCode } from "./ErrorCode";

/**
 * An error inside another message: a stream closed with an error, a failed job.
 */
export type ErrorBody = { code: ErrorCode, message: string, details?: unknown, };
