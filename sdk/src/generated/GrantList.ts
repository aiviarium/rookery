import type { GrantInfo } from "./GrantInfo";

export type GrantList = { resource: string, 
/**
 * The owner's user id, who holds manage.
 */
owner: string | null, grants: Array<GrantInfo>, };
