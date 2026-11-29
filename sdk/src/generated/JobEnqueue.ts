
/**
 * `jobs.enqueue`: a job of a kind a handler in the server runs.
 */
export type JobEnqueue = { kind: string, params: unknown, 
/**
 * A resource the job is about, such as `env://studio`.
 */
subject?: string, };
