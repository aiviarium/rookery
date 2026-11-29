import type { AuthMode } from "./AuthMode";
import type { Principal } from "./Principal";
import type { User } from "./User";

/**
 * `auth.me`.
 */
export type Me = { 
/**
 * The person; none over the Unix socket.
 */
user: User | null, principal: Principal, 
/**
 * Whether the caller has the org role admin.
 */
admin: boolean, 
/**
 * How people sign in to this server: `local` or `oidc`.
 */
auth: AuthMode, version: string, apiVersion: number, };
