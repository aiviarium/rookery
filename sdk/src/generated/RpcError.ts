import type { ErrorData } from "./ErrorData";

/**
 * A JSON-RPC 2.0 error object.
 */
export type RpcError = { code: number, message: string, data?: ErrorData, };
