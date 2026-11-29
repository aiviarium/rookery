
/**
 * `sql.query` and `sql.queryStream`. Raw SQL runs on the primary.
 */
export type SqlQuery = { sql: string, params: Array<unknown>, };
