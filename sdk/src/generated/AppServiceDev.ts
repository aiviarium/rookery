
export type AppServiceDev = { 
/**
 * The program and its arguments, without a shell. `{port}` is replaced by the port the kernel picks.
 */
command: Array<string>, 
/**
 * Relative to the plugin folder; the folder itself when missing.
 */
cwd?: string, };
