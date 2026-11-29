
/**
 * The result of `env.portUrl`: an address on the ports' own origin that signs the browser in to
 * that one port once, within a minute, and then shows `path`.
 */
export type PortUrl = { url: string, 
/**
 * The origin the port is served on.
 */
origin: string, };
