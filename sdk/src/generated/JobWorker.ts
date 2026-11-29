
/**
 * A job's worker, a service instead of the host half (docs/platform-split.md, "Jobs handled by a service").
 */
export type JobWorker = { 
/**
 * The id of a service in the plugin's `services` that speaks rookery.v1 (a `grpc` endpoint, or none).
 */
service: string, };
