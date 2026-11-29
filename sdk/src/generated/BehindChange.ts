
/**
 * Something that changed since a host was applied: rookery itself or a plugin.
 */
export type BehindChange = { 
/**
 * `rookery`, or a plugin's id.
 */
id: string, 
/**
 * The version the host was applied with.
 */
from: string, 
/**
 * The version there is now; empty for a plugin that is gone, the same
 * as `from` for one whose files changed.
 */
to: string, };
