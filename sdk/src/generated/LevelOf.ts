
/**
 * `access.levelOf`: the level of a person, `user:<id>`, such as one a plugin is about to tell of a
 * resource. An admin names the plugin it asks for.
 */
export type LevelOf = { resource: string, principal: string, plugin?: string, };
