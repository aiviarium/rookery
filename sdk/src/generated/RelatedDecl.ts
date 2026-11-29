
/**
 * Rows of a collection of this plugin that reference the record, listed on its page, each as a collection view
 * filtered by that reference.
 */
export type RelatedDecl = { 
/**
 * A collection of this plugin.
 */
collection: string, 
/**
 * A `ref` field of that collection that points at this collection's rows (or a `refs` field that lists them).
 */
by: string, 
/**
 * The heading; the related collection's `display.title` when missing.
 */
title?: string, };
