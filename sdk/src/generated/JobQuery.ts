import type { JobState } from "./JobState";

/**
 * `jobs.list`: the newest first. Admins see every job, others those they enqueued.
 */
export type JobQuery = { state?: JobState, kind?: string, subject?: string, before?: string, limit?: number, };
