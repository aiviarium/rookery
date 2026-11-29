
export type JobAttemptInfo = { attempt: number, startedAt: string, finishedAt?: string, 
/**
 * `succeeded`, `failed` or `cancelled`; absent while it runs.
 */
outcome?: string, error?: string, };
