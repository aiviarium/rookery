
/**
 * An entry of the entity index: enough to render a chip without asking the owning plugin.
 */
export type EntityInfo = { uri: string, scheme: string, id: string, title: string, subtitle: string | null, icon: string | null, spaceId: string | null, parent: string | null, plugin: string | null, private: boolean, updatedAt: string, 
/**
 * Set when the entity is in the trash.
 */
deletedAt: string | null, };
