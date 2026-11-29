
/**
 * `entities.alias` (plugins): `uri`, in a scheme of the plugin, now names the entity `target`. Resolving it
 * gives the target, access to it is the target's, and references to it are the target's backlinks.
 */
export type EntityAlias = { uri: string, target: string, };
