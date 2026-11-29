
/**
 * The params of an `events.dropped` notification: events of a subscription that did not fit on a
 * slow connection were dropped. Events are at most once; a client that needs what it missed reads
 * it again, or subscribes again.
 */
export type EventsDropped = { subscription: string, 
/**
 * How many were dropped since the last `events.dropped` of the subscription.
 */
dropped: number, };
