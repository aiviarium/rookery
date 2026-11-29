
/**
 * `notify.send`: a plugin, or an admin, puts a notification in a person's inbox.
 */
export type NotifySend = { plugin?: string, user: string, kind: string, title: string, body?: string, data?: unknown, 
/**
 * The answers it offers, such as approve and deny.
 */
actions?: Array<string>, };
