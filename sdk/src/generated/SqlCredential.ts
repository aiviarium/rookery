
/**
 * The result of `sql.credential` and `sql.rotateCredential`: the connection URL (it holds the password).
 */
export type SqlCredential = { url: string, role: string, };
