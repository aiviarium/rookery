
/**
 * The job a handler runs for, in its call context.
 */
export type JobContext = { id: string, name: string, attempt: number, maxAttempts: number, };
