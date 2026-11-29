import type { Change } from "./Change";
import type { ErrorBody } from "./ErrorBody";

/**
 * Notification `data.changed`, to clients for `data.live` and to host halves for `data.subscribe`.
 */
export type DataChanged = { subscription: string, changes: Array<Change>, 
/**
 * The subscriber missed changes the log no longer has: refetch, then go on from `seq`.
 */
reset?: number, 
/**
 * The subscription ended, for the reason in `error` (such as `FORBIDDEN` once the subscriber lost
 * view on the space it follows). Nothing follows it, and it carries no changes.
 */
ended?: boolean, error?: ErrorBody, };
