
/**
 * `env.writeFile`. Missing folders are made.
 */
export type EnvFileWrite = { env: string, path: string, base64: string, 
/**
 * Replace a file that is there; otherwise one that is there is a `CONFLICT`.
 */
overwrite?: boolean, 
/**
 * Write only while the file's SHA-256 is this, as `env.readFile` gave it; otherwise, or
 * when the file is gone, `CONFLICT`. Implies `overwrite`.
 */
ifMatch?: string, };
