import type { ChangeOp } from "./ChangeOp";

/**
 * One committed change.
 */
export type Change = { seq: number, collection: string, id: string, op: ChangeOp, rev: number, spaceId: string | null, at: string, 
/**
 * The row after the change. `null` when it is gone, or (in `data.changed` to clients) when the
 * subscriber may not read it.
 */
row: Record<string, unknown> | null, };
