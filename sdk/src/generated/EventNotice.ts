
/**
 * The params of an `events.event` notification.
 */
export type EventNotice = { subscription: string, 
/**
 * `<plugin>/<name>`.
 */
name: string, payload: unknown, };
