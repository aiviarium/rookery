import type { CollectionScope } from "./CollectionScope";
import type { EnumValue } from "./EnumValue";
import type { FieldFormat } from "./FieldFormat";
import type { FieldIndex } from "./FieldIndex";
import type { FieldKind } from "./FieldKind";
import type { VectorMetric } from "./VectorMetric";

/**
 * A field of a collection. The store's `FieldDef` reads the same JSON.
 */
export type FieldContribution = { name: string, type: FieldKind, maxBytes?: number, dimensions?: number, metric?: VectorMetric, 
/**
 * The values of an `enum` field.
 */
values?: Array<EnumValue>, 
/**
 * Allowed transitions between `enum` values: `from -> to[]`.
 */
transitions?: Record<string, string[]>, 
/**
 * `ref`, `refs`: the scheme referenced; a bare id is then accepted.
 */
to?: string, 
/**
 * `sequence`: what the counter is per.
 */
per?: CollectionScope, search: boolean, 
/**
 * Boolean for ordinary fields, `hnsw` or `none` for vectors; a vector without it is indexed by `hnsw`.
 */
index?: FieldIndex, unique: boolean, caseInsensitive: boolean, required: boolean, min?: number, max?: number, minLength?: number, maxLength?: number, pattern?: string, default?: unknown, title?: string, label?: string, description?: string, format?: FieldFormat, visibleWhen?: Record<string, unknown>, editableWhen?: Record<string, unknown>, 
/**
 * `format: currency`: the ISO 4217 code of the amount (`EUR`). Without it a currency field shows a plain
 * number. The store ignores it.
 */
currency?: string, 
/**
 * `boolean`: what the field's `true` and `false` are called where they are shown ("Needs attention",
 * "Routine"), in place of Yes and No. The store ignores them.
 */
trueTitle?: string, falseTitle?: string, };
