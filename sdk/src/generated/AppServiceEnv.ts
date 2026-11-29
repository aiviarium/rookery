
/**
 * An environment variable of a service: a setting of the plugin, a secret setting of the plugin, or a
 * literal value.
 */
export type AppServiceEnv = { setting: string, } | { secret: string, } | { value: string, };
