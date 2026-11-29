import type { JobAttemptInfo } from "./JobAttemptInfo";
import type { JobInfo } from "./JobInfo";

export type JobDetail = { job: JobInfo, attempts: Array<JobAttemptInfo>, };
