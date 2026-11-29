import type { EnvInfo } from "./EnvInfo";

/**
 * The event `rookery/env.changed`: a host's state, type or access changed, or it was removed.
 * `environment` is as `env.get` gives it to the subscriber, and absent once it is removed.
 */
export type EnvChanged = { 
/**
 * `env://<name>`.
 */
env: string, environment?: EnvInfo, removed?: boolean, };
