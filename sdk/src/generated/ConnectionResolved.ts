import type { ConnectionInfo } from "./ConnectionInfo";

/**
 * A connection with its credential, for the code that uses it.
 */
export type ConnectionResolved = { connection: ConnectionInfo, credential: string | null, };
