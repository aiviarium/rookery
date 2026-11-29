
/**
 * The result of `env.readFile`.
 */
export type FileData = { base64: string, size: number, 
/**
 * SHA-256 of the content, lower-case hex: the version `env.writeFile` can name in `ifMatch`.
 */
sha256: string, };
