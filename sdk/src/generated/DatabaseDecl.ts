import type { DatabaseMigrations } from "./DatabaseMigrations";

/**
 * `database` in `plugin.json` (docs/platform-split.md, "Raw SQL / Enabling it").
 */
export type DatabaseDecl = { 
/**
 * Raw SQL through the kernel: read views over the plugin's collections and a schema of its own.
 */
sql: boolean, 
/**
 * Also give the plugin's services a connection string (`ROOKERY_DATABASE_URL`). Needs `sql`.
 */
direct: boolean, 
/**
 * Who runs the migrations of the raw schema: the kernel (`migrations/sql/*.sql`, the default) or the
 * plugin's service with its ORM, in which case the plugin ships no SQL files.
 */
migrations: DatabaseMigrations, };
