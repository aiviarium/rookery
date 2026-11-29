import type { BehindChange } from "./BehindChange";

/**
 * How a host's configuration differs from what rookery would apply now.
 */
export type Behind = { 
/**
 * rookery first when its version changed, then the plugins.
 */
changes: Array<BehindChange>, };
