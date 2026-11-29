
/**
 * `entities.text` (rookery.v1's `Entities.Text`): entities as text, to read, search or hand to a model. Each is
 * turned into text by the plugin that owns it (the handler `entities.text:<scheme>`, which `rookery.entities.text`
 * registers or an entity type's `textHandler` binds to a service method), or, for a row of an entity collection,
 * generated from its fields, and only if the caller may read it.
 */
export type EntityTextQuery = { uris: Array<string>, 
/**
 * Per entity; longer text is cut (`truncated`). Default 20000 characters, at most 200000.
 */
maxChars?: number, };
