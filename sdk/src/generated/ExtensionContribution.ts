
export type ExtensionContribution = { 
/**
 * The contributing plugin.
 */
plugin: string, 
/**
 * The contribution as declared; it matches the point's schema.
 */
value: unknown, 
/**
 * The service of the contributor that the contribution names in its `service` field, when the contributor
 * provides it (`provides.services`): the owner of the point may call its methods with `services.call` and
 * `services.stream`, and the methods the contribution names are in `value`.
 */
service?: string, };
