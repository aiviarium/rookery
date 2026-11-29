
/**
 * `schedules.fire`: run a schedule's job now, as a firing would (on behalf of its user), with `params`
 * merged into the schedule's. A plugin fires its own schedules (a webhook that starts what a person set
 * up), a person theirs ("run now").
 */
export type ScheduleFire = { id: string, params?: Record<string, unknown>, };
