import type { NotificationInfo } from "./NotificationInfo";

/**
 * Notification `notify.new`: one of a person's notifications, on their connections.
 */
export type NotifyNew = { notification: NotificationInfo, unread: number, 
/**
 * Whether the person asked for this kind natively, from `notify.setPref`.
 */
native: boolean, };
