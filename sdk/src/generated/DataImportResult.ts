import type { ImportFailure } from "./ImportFailure";

export type DataImportResult = { inserted: number, 
/**
 * Rows `upsert` found and changed.
 */
updated: number, failed: Array<ImportFailure>, };
