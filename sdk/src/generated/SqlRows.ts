import type { SqlColumn } from "./SqlColumn";

/**
 * The result of `sql.query`.
 */
export type SqlRows = { columns: Array<SqlColumn>, rows: Array<Record<string, unknown>>, };
