
export type ScheduleInfo = { id: string, plugin: string, name: string, subject: string | null, title?: string, 
/**
 * The job each firing enqueues.
 */
job: string, params: Record<string, unknown>, cron?: string, everySecs?: number, timezone: string, 
/**
 * `once`, `skip` or `all`.
 */
missed: string, enabled: boolean, 
/**
 * Why the server paused it: who its jobs run as lost the right to make it.
 */
pausedReason?: string, 
/**
 * Declared in the manifest; otherwise created at runtime.
 */
declared: boolean, 
/**
 * The user it runs on behalf of.
 */
user?: string, nextRunAt?: string, lastRunAt?: string, lastJobId?: string, };
