
/**
 * A message on the stream of `topics.subscribe`.
 */
export type TopicMessage = { seq: number, payload: unknown, publishedBy: string, publishedAt: string, 
/**
 * The how-manyth delivery this is.
 */
attempt: number, };
