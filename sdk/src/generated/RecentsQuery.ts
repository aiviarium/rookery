import type { RecentKind } from "./RecentKind";

/**
 * `recents.list`: the entities or the commands, newest first.
 */
export type RecentsQuery = { kind: RecentKind, limit?: number, 
/**
 * Entities only: these schemes.
 */
schemes?: Array<string>, 
/**
 * Entities only: this space (an id).
 */
space?: string, };
