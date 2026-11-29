import type { EntityTextFormat } from "./EntityTextFormat";

export type EntityText = { uri: string, title?: string, text: string, 
/**
 * How `text` is written.
 */
format: EntityTextFormat, truncated: boolean, };
