
/**
 * A document as `documents.get`, `create` and `list` describe it.
 */
export type DocumentInfo = { id: string, 
/**
 * `document://<id>`.
 */
uri: string, parent?: string, 
/**
 * The URI mentions in the document are indexed from: the parent entity, or the document itself when
 * it has no parent or its parent is a space or a plugin.
 */
source: string, spaceId?: string, 
/**
 * The plugin that created it, if a plugin did.
 */
plugin?: string, 
/**
 * The entity index title: the first block's text, or the title given at creation while it is empty.
 */
title: string, createdBy?: string, createdAt: string, updatedAt: string, 
/**
 * The caller's level: `view` (read only), `use` (edit) or `manage`.
 */
level: string, };
