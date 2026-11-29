import type { EntityInfo } from "./EntityInfo";

export type ActivityItem = { seq: number, at: string, 
/**
 * `insert`, `update`, `delete` or `restore`.
 */
op: string, actorId: string | null, actorName: string | null, entity: EntityInfo, 
/**
 * The fields changed, where the collection keeps history.
 */
fields: Array<string>, 
/**
 * How many changes the entry stands for: a run of edits by one person is one entry.
 */
changes: number, };
