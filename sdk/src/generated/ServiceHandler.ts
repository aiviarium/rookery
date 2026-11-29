
/**
 * A contribution's handler that is a method of one of the plugin's app services (docs/platform-split.md,
 * "Binding contributions to a service"): the kernel invokes the method directly, with no host half in
 * between.
 */
export type ServiceHandler = { 
/**
 * The id of a service in the plugin's `services`.
 */
service: string, 
/**
 * A method that service declares.
 */
method: string, };
