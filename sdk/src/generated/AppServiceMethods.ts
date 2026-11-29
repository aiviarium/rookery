import type { AppServiceMethod } from "./AppServiceMethod";

/**
 * `methods`: declared inline, or a path (relative to the plugin folder) to a JSON file with the same map.
 */
export type AppServiceMethods = { [key in string]: AppServiceMethod } | string;
