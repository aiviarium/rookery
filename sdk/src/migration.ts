// What plugin.ts's migrateData gets at an upgrade: the plugin's collections as the old definition
// left them, read and written as the plugin, and the steps that change them in ways the new
// definition cannot make by growing. Each step and each write commits by itself.
import type { Row } from "./data"

export interface MigrationTx {
  renameField(collection: string, from: string, to: string): Promise<void>
  dropField(collection: string, field: string): Promise<void>
  renameCollection(from: string, to: string): Promise<void>
  dropCollection(collection: string): Promise<void>
  /** Empties a collection's trash, so the new definition may turn trash off. */
  purgeTrash(collection: string): Promise<void>
  /** Every row of a collection of the plugin. */
  each(collection: string): AsyncIterable<Row>
  insert(collection: string, values: Record<string, unknown>, opts?: { space?: string }): Promise<Row>
  update(collection: string, id: string, patch: Record<string, unknown>): Promise<Row>
  delete(collection: string, id: string): Promise<void>
  log(...args: unknown[]): void
}
