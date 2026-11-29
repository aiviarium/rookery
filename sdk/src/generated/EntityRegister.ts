
/**
 * `entities.register` (plugins): an entity that is not a collection row, in a scheme the plugin
 * declares in `entityTypes`.
 */
export type EntityRegister = { uri: string, title: string, subtitle?: string, icon?: string, 
/**
 * More text to search.
 */
searchText?: string, 
/**
 * A space id; the entity inherits the space's grants unless it has a parent.
 */
space?: string, parent?: string, private: boolean, 
/**
 * Outgoing references, for backlinks.
 */
refs?: Array<string>, };
