
/**
 * One inbound reference (`data.refsTo`): where `uri` is referenced or mentioned.
 */
export type Backlink = { 
/**
 * The referencing entity, or `row://<plugin>/<collection>/<id>` for rows that are not entities.
 */
source: string, 
/**
 * The field the reference is in.
 */
field: string, plugin: string | null, collection: string | null, rowId: string | null, title: string | null, icon: string | null, 
/**
 * The source's subtitle in the entity index (its state, say).
 */
subtitle?: string, 
/**
 * When the reference was first made (RFC 3339). It stays while the source keeps referencing.
 */
at: string, };
