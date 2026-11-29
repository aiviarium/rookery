// What a migration's transform step gets: the plugin's collections, read and written as the plugin.
// The steps around it run in the migration's transaction; a transform step's writes are its own.
import type { Row } from "./data"

export interface MigrationTx {
  /** Every row of a collection of the plugin. */
  each(collection: string): AsyncIterable<Row>
  insert(collection: string, values: Record<string, unknown>, opts?: { space?: string }): Promise<Row>
  update(collection: string, id: string, patch: Record<string, unknown>): Promise<Row>
  delete(collection: string, id: string): Promise<void>
  log(...args: unknown[]): void
}
