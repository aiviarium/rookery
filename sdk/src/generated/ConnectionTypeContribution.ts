import type { OAuthContribution } from "./OAuthContribution";
import type { ServiceHandler } from "./ServiceHandler";
import type { SettingScope } from "./SettingScope";

/**
 * A kind of external service the plugin connects to. The shell builds the form for a connection from
 * `fields`; the values of the `secret` fields are sealed and reach only this plugin's host half.
 */
export type ConnectionTypeContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, 
/**
 * Ids the type was known by before: connections stored under one of them become connections of this
 * type when the plugin loads. For a type that moved into a plugin from the platform or from another
 * plugin.
 */
aliases?: Array<string>, title: string, description?: string, icon?: string, 
/**
 * A JSON Schema of an object: the connection's fields.
 */
fields: Record<string, unknown>, 
/**
 * Names of the fields whose values are secret.
 */
secret: Array<string>, 
/**
 * Where connections of this type can be made. All three when missing.
 */
scopes?: Array<SettingScope>, 
/**
 * Sign in to the service with an OAuth2 authorization code flow; the kernel handles the redirect.
 */
oauth?: OAuthContribution, 
/**
 * The host half registers a test with `rookery.connections.test(type, fn)`.
 */
test: boolean, 
/**
 * Or a method of one of the plugin's app services tests the connection: it gets `{ connection }` (secrets
 * revealed) and answers `{ ok, message, details? }`. A type with one needs no host half and has a test.
 */
testHandler?: ServiceHandler, };
