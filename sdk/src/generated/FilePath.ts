
/**
 * `env.readFile`, `env.listDir`, `env.stat`: a path on the host, inside its roots.
 */
export type FilePath = { env: string, 
/**
 * Absolute, inside the host's roots.
 */
path: string, };
