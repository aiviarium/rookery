import type { DirEntry } from "./DirEntry";

/**
 * The result of `env.listDir`.
 */
export type DirListing = { path: string, entries: Array<DirEntry>, };
