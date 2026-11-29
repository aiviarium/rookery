import type { RecentKind } from "./RecentKind";

/**
 * `recents.forget`: one entry, or every entry of the kind.
 */
export type RecentForget = { kind: RecentKind, key?: string, };
