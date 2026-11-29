import type { RecentKind } from "./RecentKind";

/**
 * `recents.touch`: the user opened an entity (`key` is its URI) or ran a command (`key` is its id).
 */
export type RecentTouch = { kind: RecentKind, key: string, };
