import type { DeliveryInfo } from "./DeliveryInfo";

export type WebhookInfo = { plugin: string, 
/**
 * `<plugin>.<name>`.
 */
id: string, title?: string, 
/**
 * `/hooks/<plugin>/<name>`.
 */
path: string, job: string, 
/**
 * The verification scheme: `github`, `hmac`, `stripe`, `slack`, `standard`, `none`.
 */
scheme: string, 
/**
 * Where the secret comes from, for people: `secret webhook` or `connection github`.
 */
secret?: string, 
/**
 * Whether the secret is set.
 */
ready: boolean, deliveries: Array<DeliveryInfo>, };
