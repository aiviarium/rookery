import type { AppServiceSource } from "./AppServiceSource";
import type { AppServiceStatus } from "./AppServiceStatus";

/**
 * A row of Admin → App services.
 */
export type AppServiceInfo = { plugin: string, 
/**
 * The plugin's name.
 */
pluginName: string, service: string, title: string, optional: boolean, 
/**
 * The plugin is enabled for the deployment.
 */
enabled: boolean, 
/**
 * It has a `dev` command.
 */
dev: boolean, status: AppServiceStatus, 
/**
 * Where the kernel sends requests (never the secret).
 */
url?: string, 
/**
 * Where an external URL comes from, when there is one.
 */
external?: AppServiceSource, 
/**
 * The environment variable that sets the URL from the configuration.
 */
configVar: string, 
/**
 * The last error seen (a failed health check, an exit), kept after it recovers.
 */
lastError?: string, 
/**
 * When `last_error` happened, unix ms.
 */
lastErrorAt?: number, 
/**
 * What the deployment has still to configure before the service's pages open (an `isolate` service without
 * `ROOKERY_SERVICE_HOST`).
 */
needs?: string, };
