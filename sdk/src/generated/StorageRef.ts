import type { Scope } from "./Scope";

/**
 * `storage.get` and `storage.delete`.
 */
export type StorageRef = { plugin?: string, scope: Scope, key: string, 
/**
 * For `storage.delete`: only at this revision.
 */
revision?: number, 
/**
 * The space of the `space` scope, or the space to resolve in.
 */
space?: string, };
