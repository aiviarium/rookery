import type { Grant } from "./Grant";

/**
 * A space as the caller sees it.
 */
export type SpaceInfo = { id: string, 
/**
 * `personal`, or a kind a plugin contributes (`<plugin>.<name>`).
 */
kind: string, name: string, 
/**
 * The URL segment: `/<slug>/<plugin>/<view>`. `~` is always the caller's own personal space.
 */
slug: string, personal: boolean, 
/**
 * The caller's level on the space.
 */
level: Grant | null, owner: string | null, };
