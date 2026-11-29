
/**
 * `documents.open` (clients on `/ws`): opens a stream carrying y-protocols messages, each framed as a
 * varuint length followed by the message (`[0, step, …]` sync, `[1, …]` awareness). The kernel starts
 * with its sync step 1 and the awareness of everyone present; the client answers with its own step 1,
 * which is how edits made offline reach the kernel on reconnect.
 */
export type DocumentOpen = { id: string, };
