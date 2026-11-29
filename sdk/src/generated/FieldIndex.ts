import type { VectorIndex } from "./VectorIndex";

/**
 * Vector indexes share the manifest's `index` attribute with ordinary boolean indexes.
 */
export type FieldIndex = boolean | VectorIndex;
