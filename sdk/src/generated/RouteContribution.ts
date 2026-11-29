
/**
 * A URL of a view. `path` is inside the plugin's namespace: `/` is `/<namespace>`, `/issue/:key` is
 * `/<namespace>/issue/<key>`. `:name` matches one segment, a last `*name` the rest. With `context`, the
 * route is mounted under that context's prefix (`/s/<space>/<namespace>/issue/<key>` for `rookery.space`).
 */
export type RouteContribution = { path: string, view: string, 
/**
 * A context id (`rookery.space`, or a plugin's own) the route is mounted under.
 */
context?: string, };
