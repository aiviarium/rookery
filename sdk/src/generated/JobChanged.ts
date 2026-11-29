import type { JobInfo } from "./JobInfo";

/**
 * Notification `jobs.changed`: one of the user's jobs (or, for admins, any job) changed.
 */
export type JobChanged = { job: JobInfo, };
