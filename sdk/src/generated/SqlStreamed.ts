import type { SqlColumn } from "./SqlColumn";

/**
 * The result of `sql.queryStream`: the stream the rows arrive on, one JSON object per line, after which the
 * stream ends.
 */
export type SqlStreamed = { stream: number, columns: Array<SqlColumn>, };
