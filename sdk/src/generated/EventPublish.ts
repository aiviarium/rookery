
/**
 * `events.publish`: at most once, to the connections subscribed now. With `user`, to that person's
 * connections alone.
 */
export type EventPublish = { plugin?: string, name: string, payload: unknown, user?: string, };
