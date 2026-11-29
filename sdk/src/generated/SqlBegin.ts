import type { SqlLease } from "./SqlLease";

/**
 * `sql.begin`: the options of a transaction. With `lease`, it commits only while the caller still holds that
 * lease with that token; otherwise it is
 * rolled back and the commit is `CONFLICT` with `details.condition` `lease`, as a fenced batch gives.
 */
export type SqlBegin = { lease?: SqlLease | null, };
