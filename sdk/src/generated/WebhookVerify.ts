import type { SecretSource } from "./SecretSource";
import type { WebhookScheme } from "./WebhookScheme";

export type WebhookVerify = { scheme: WebhookScheme, 
/**
 * The secret. Every scheme but `none` needs one.
 */
secret?: SecretSource, 
/**
 * `hmac`: `sha256` (default), `sha1` or `sha512`.
 */
algorithm?: string, 
/**
 * `hmac`: the header with the signature. Default `X-Signature`.
 */
header?: string, 
/**
 * `hmac`: text before the signature, such as `sha256=`.
 */
prefix?: string, 
/**
 * `hmac`: `hex` (default) or `base64`.
 */
encoding?: string, 
/**
 * `hmac`: a header with a unix timestamp; the signature is then over `<timestamp>.<body>`.
 */
timestampHeader?: string, 
/**
 * `hmac`: a header with a delivery id, for replay protection.
 */
deliveryHeader?: string, 
/**
 * How old a timestamp may be, in seconds. Default 300.
 */
toleranceSecs?: number, };
