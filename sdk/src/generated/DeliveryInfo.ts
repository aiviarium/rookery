
export type DeliveryInfo = { 
/**
 * The delivery's id; for refusals, which are counted per minute, the minute's.
 */
id: string, 
/**
 * `accepted`, or `refused` and `duplicate` (a replay), which are counted per minute and status.
 */
outcome: string, 
/**
 * How many requests of the minute were refused with this status.
 */
count?: number, status: number, reason?: string, jobId?: string, bytes: number, receivedAt: string, };
