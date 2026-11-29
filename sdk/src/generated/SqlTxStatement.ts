
/**
 * `sql.txQuery` and `sql.txExecute`.
 */
export type SqlTxStatement = { tx: string, sql: string, params: Array<unknown>, };
