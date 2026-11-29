import type { ServiceHandler } from "./ServiceHandler";

/**
 * A method the client half calls with `rpc.call`, or reads as a stream with `rpc.stream` (`contributes.rpc`).
 * With a `handler` it is a method of an app service; without one, the host half handles it with
 * `rookery.rpc.handle` (`rookery.rpc.stream` for a stream), as without a declaration.
 */
export type RpcContribution = { method: string, handler?: ServiceHandler, 
/**
 * The method answers with a stream of chunks, which the client half or a page in a frame reads with
 * `stream` (`rpc.stream`) instead of `call`. Bound to an app service method that streams, or served by the
 * host half with `rookery.rpc.stream`.
 */
stream?: boolean, 
/**
 * The limit on the whole stream, in seconds: 30 by default, at most 300. Only for `stream`.
 */
timeoutSecs?: number, };
