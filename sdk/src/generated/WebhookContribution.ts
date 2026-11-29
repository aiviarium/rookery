import type { WebhookVerify } from "./WebhookVerify";

/**
 * An incoming webhook at `/hooks/<plugin>/<name>`. Each accepted delivery enqueues `job`.
 */
export type WebhookContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, job: string, title?: string, 
/**
 * How deliveries prove where they come from. Required; `{ "scheme": "none" }` accepts anything.
 */
verify: WebhookVerify, 
/**
 * The largest body accepted, in bytes. Default 1 MiB, at most 16 MiB.
 */
maxBytes?: number, };
