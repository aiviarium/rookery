import type { PinKind } from "./PinKind";

/**
 * `pins.add`. Pinning the same thing twice returns the first pin.
 */
export type PinAdd = { kind: PinKind, target: string, path?: string, 
/**
 * The space a pinned view opens in (an id).
 */
viewSpace?: string, 
/**
 * Share the pin with this space's members (an id) instead of keeping it personal. Needs `use` on it.
 */
sharedIn?: string, title?: string, icon?: string, };
