
/**
 * A schedule that runs as the plugin's service principal.
 */
export type ScheduleContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, 
/**
 * The job it enqueues, one of the plugin's.
 */
job: string, title?: string, 
/**
 * A cron expression (5 fields, or 6 with seconds), in `timezone`.
 */
cron?: string, 
/**
 * Or a fixed interval in seconds.
 */
everySecs?: number, 
/**
 * An IANA time zone. Default UTC.
 */
timezone?: string, 
/**
 * Runs missed while the server was down: `once` (default), `skip` or `all`.
 */
missed?: string, params?: Record<string, unknown>, 
/**
 * Whether it starts running. Default true; an admin pauses and resumes it.
 */
enabled?: boolean, };
