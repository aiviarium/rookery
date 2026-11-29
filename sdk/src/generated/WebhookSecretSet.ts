
/**
 * `webhooks.setSecret` (admins): stores the secret a webhook declared as `{ "secret": "<name>" }`.
 */
export type WebhookSecretSet = { 
/**
 * `<plugin>.<name>`.
 */
id: string, secret: string, };
