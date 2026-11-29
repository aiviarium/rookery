
/**
 * The result of `env.writeFile`.
 */
export type FileWritten = { 
/**
 * SHA-256 of what was written, the file's version from now on.
 */
sha256: string, size: number, };
