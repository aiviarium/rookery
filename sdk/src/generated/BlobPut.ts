
/**
 * `blobs.put`: up to 8 MiB in base64.
 */
export type BlobPut = { name?: string, contentType: string, data: string, };
