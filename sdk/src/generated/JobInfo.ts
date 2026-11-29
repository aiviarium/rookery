import type { ErrorBody } from "./ErrorBody";
import type { JobState } from "./JobState";

export type JobInfo = { id: string, kind: string, state: JobState, params: unknown, subject: string | null, attempts: number, maxAttempts: number, cancelRequested: boolean, progress: unknown, result: unknown, error: ErrorBody | null, enqueuedBy: string, createdAt: string, startedAt: string | null, finishedAt: string | null, };
