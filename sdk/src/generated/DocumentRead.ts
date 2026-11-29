import type { DocumentFormat } from "./DocumentFormat";

/**
 * `documents.read`: the current content, or a version's (`version`).
 */
export type DocumentRead = { id: string, format?: DocumentFormat, version?: string, };
