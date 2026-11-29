import type { EnumTone } from "./EnumTone";

/**
 * One option of an `enum` field: either a bare value string or `{ value, title?, tone? }`.
 */
export type EnumValue = string | { value: string, title?: string, tone?: EnumTone, };
