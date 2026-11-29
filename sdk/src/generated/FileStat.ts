import type { DirEntry } from "./DirEntry";

/**
 * The result of `env.stat`: `entry` is absent when nothing is there.
 */
export type FileStat = { path: string, entry?: DirEntry, };
