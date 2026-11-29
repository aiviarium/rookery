import type { ServiceHandler } from "./ServiceHandler";

/**
 * A URI scheme the plugin owns: how its entities look and which view opens them.
 */
export type EntityTypeContribution = { scheme: string, title: string, icon?: string, 
/**
 * The view `/e/<scheme>/<id>` opens, with the id as its path.
 */
view?: string, description?: string, 
/**
 * A method of one of the plugin's app services that turns an entity of this scheme into text
 * (`{ uri, scheme, id }` in, `{ text, title?, format? }` or null out), instead of the host half's
 * `rookery.entities.text`.
 */
textHandler?: ServiceHandler, };
