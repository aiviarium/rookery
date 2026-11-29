
/**
 * One declared method of a service: what it takes and answers, as JSON Schemas.
 */
export type AppServiceMethod = { description?: string, 
/**
 * The params' JSON Schema; the kernel checks a call against it before the call leaves the kernel.
 */
params?: unknown, 
/**
 * The result's JSON Schema.
 */
result?: unknown, 
/**
 * How long one call may run, at most [`METHOD_TIMEOUT_MAX_SECS`]. Default [`METHOD_TIMEOUT_SECS`].
 */
timeoutSecs?: number, 
/**
 * Answers with a stream of chunks (`InvokeStream`, the host half's `stream`) instead of one result.
 */
stream: boolean, 
/**
 * Safe to run twice: when the replica's connection drops before any response, the kernel may call another
 * replica (docs/apps.md, "App services"). Without it such a call fails with `UNAVAILABLE`, because the first
 * replica may have run it.
 */
idempotent: boolean, };
