import type { CollectionEntityText } from "./CollectionEntityText";

/**
 * Rows of a collection are entities `<scheme>://<id>`.
 */
export type CollectionEntity = { scheme: string, 
/**
 * The field holding the title.
 */
title: string, subtitle?: string, icon?: string, 
/**
 * A `ref` field naming the parent; the row's space otherwise.
 */
parent?: string, 
/**
 * A `boolean` field marking rows private.
 */
private?: string, 
/**
 * The text of a row (`entities.text`): generated from its fields (the default, `true`), only from some of
 * them, or none (`false`: the rows have no text).
 */
text?: CollectionEntityText, };
