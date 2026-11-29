
/**
 * A lease as a transaction's condition: the plugin's key and the token its grant returned. The holder is the
 * caller.
 */
export type SqlLease = { key: string, token: number, };
