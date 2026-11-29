import type { ErrorBody } from "./ErrorBody";
import type { JobState } from "./JobState";

/**
 * The last line on the stream of `jobs.follow`.
 */
export type JobEnd = { state: JobState, result: unknown, error: ErrorBody | null, };
