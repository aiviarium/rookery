
/**
 * `sql.txPublish`: a topic message in a transaction.
 * The topic must be one the plugin declares and the payload must satisfy its schema when this call is made; the
 * message is written and numbered when the transaction commits, and not at all when it rolls back.
 */
export type SqlTxPublish = { tx: string, topic: string, payload: unknown, };
