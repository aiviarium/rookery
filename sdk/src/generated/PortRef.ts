
/**
 * `env.portUrl`: where a browser opens a port of a host.
 */
export type PortRef = { env: string, port: number, 
/**
 * The path under the port, `/` when absent.
 */
path?: string, };
