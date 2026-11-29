
/**
 * A context: a route prefix with one parameter, which gives the views mounted under it a value (a space, a
 * CRM's account). `prefix` is inside the plugin's namespace, like a route's path: `/:account`.
 */
export type ContextContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, prefix: string, icon?: string, };
