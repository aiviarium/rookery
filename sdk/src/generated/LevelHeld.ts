import type { Grant } from "./Grant";

/**
 * The caller's level on a resource: none, view, use or manage. An admin holds manage on all.
 */
export type LevelHeld = { level: Grant | null, };
