
/**
 * `documents.create`. The caller needs `use` on `parent`; without a parent the document belongs to the
 * caller alone (they own it, and share it like any entity).
 */
export type DocumentCreate = { 
/**
 * The entity the document is attached to (`note://…`, `issue://…`). Permissions inherit from it, and
 * mentions in the document are references from it (see `DocumentInfo.source`).
 */
parent?: string, 
/**
 * The space it belongs to (an id). Defaults to the parent's space, then the caller's current space.
 */
space?: string, 
/**
 * The entity title until the document has text of its own (its first block names it after that).
 */
title?: string, 
/**
 * Initial content as ProseMirror JSON (a `doc` node, or a list of block nodes).
 */
content?: unknown, 
/**
 * Initial content as Markdown, when `content` is not given.
 */
markdown?: string, };
