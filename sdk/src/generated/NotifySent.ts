import type { NotificationInfo } from "./NotificationInfo";

/**
 * The result of `notify.send`: none when the person muted the kind.
 */
export type NotifySent = { notification: NotificationInfo | null, };
