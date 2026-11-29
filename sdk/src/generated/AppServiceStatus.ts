import type { AppServicePlacement } from "./AppServicePlacement";
import type { AppServiceState } from "./AppServiceState";

/**
 * `appServices.status`, and what `appServices.changed` carries.
 */
export type AppServiceStatus = { state: AppServiceState, placement?: AppServicePlacement, 
/**
 * Why it is down or absent (only returned to admins and server-side callers in `appServices.status`;
 * omitted from `appServices.changed`).
 */
detail?: string, };
