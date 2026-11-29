import type { FileKind } from "./FileKind";

export type DirEntry = { name: string, kind: FileKind, size: number, 
/**
 * RFC 3339, when known.
 */
modified?: string, };
