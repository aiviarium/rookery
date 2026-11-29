import type { JobWorker } from "./JobWorker";

/**
 * Background work the host half registers with `rookery.jobs.register`.
 */
export type JobContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, description?: string, 
/**
 * How long one attempt may run, in seconds. Default 3600, at most 86400.
 */
timeoutSecs?: number, 
/**
 * Attempts before the job fails for good. Default 3.
 */
maxAttempts?: number, 
/**
 * The first retry waits this long; each later one twice as long. Default 10.
 */
backoffSecs?: number, 
/**
 * At most this many of this job run at once. For a job handled by the host half the default is the plugin's
 * limit; for a job handled by a service it is no limit beyond the slots its replicas offer. Across all
 * replicas of the service.
 */
concurrency?: number, 
/**
 * Who handles the job. Without it the plugin's host half does (`rookery.jobs.register`); with it a service of
 * the plugin pulls the job over `rookery.v1.Jobs.Work`, and the host half never sees it.
 */
worker?: JobWorker, 
/**
 * Clients (the plugin's client half, scripts) may enqueue it as the signed-in user.
 */
client: boolean, 
/**
 * The shape of the job's params, a JSON Schema. For a job a service handles, `rookery gen` writes the params
 * type its handler takes from it. The kernel checks every enqueue against it (`INVALID` with the offending
 * paths), compiled once when the manifest is read.
 */
params?: Record<string, unknown>, 
/**
 * The shape of the job's result, a JSON Schema. `rookery gen` writes the result type of a service's handler
 * from it.
 */
result?: Record<string, unknown>, };
