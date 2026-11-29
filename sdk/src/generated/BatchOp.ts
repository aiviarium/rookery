import type { FieldOp } from "./FieldOp";

/**
 * One operation of `data.batch`.
 */
export type BatchOp = { "op": "upsert", collection: string, values: Record<string, unknown>, on: Array<string>, } | { "op": "publish", topic: string, payload: unknown, } | { "op": "enqueue", job: string, params: Record<string, unknown>, } | { "op": "insert", collection: string, values: Record<string, unknown>, } | { "op": "update", ops?: { [key in string]: FieldOp }, collection: string, id: string, patch: Record<string, unknown>, rev?: number, } | { "op": "delete", collection: string, id: string, } | { "op": "restore", collection: string, id: string, };
