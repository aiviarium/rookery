import type { EntityTextFormat } from "./EntityTextFormat";

/**
 * What the owner of an entity type answers to `entities.text:<scheme>`, or null for no text.
 */
export type EntityTextResult = { title?: string, text: string, 
/**
 * Plain when missing.
 */
format?: EntityTextFormat, };
