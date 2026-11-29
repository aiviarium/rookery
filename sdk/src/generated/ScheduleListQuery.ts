
export type ScheduleListQuery = { 
/**
 * Admins: every schedule. Otherwise the caller's own (and, for a plugin, its declared ones).
 */
all?: boolean, plugin?: string, };
