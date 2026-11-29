import type { ErrorBody } from "./ErrorBody";

/**
 * `streams.close`: ends both directions. An error says why.
 */
export type StreamClose = { stream: number, error?: ErrorBody, };
