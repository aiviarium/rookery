import type { ViewLayout } from "./ViewLayout";
import type { ViewSort } from "./ViewSort";

/**
 * A view of a collection's rows that the shell renders (docs/platform-split.md, "Declared views"). The rows are
 * read with the ordinary data calls as the signed-in user, so the collection's scope and access apply. Which
 * field is a row's title, which one is its status and what a row opens come from the collection's `display`.
 */
export type CollectionViewDecl = { 
/**
 * A collection of this plugin.
 */
name: string, 
/**
 * The layouts a person can choose between; the first is the one the view opens in. `["table"]` when
 * missing.
 */
layouts?: Array<ViewLayout>, 
/**
 * The fields shown as columns, in order. The collection's `display.fields` (every field that is not `json`
 * or `richtext` when it has none), with the primary field first, when missing.
 */
columns?: Array<string>, 
/**
 * The order rows come in until a person sorts.
 */
sort?: Array<ViewSort>, 
/**
 * A filter (`where`) added to every query of the view, for a view of the rows that match it. People's
 * filters come on top.
 */
filter?: Record<string, unknown>, 
/**
 * An `enum` field the rows are grouped by: the board's columns, and the groups of a table or a list, in the
 * order the field declares its values. A board without it uses the collection's `display.status`. People
 * may group by another enum field of the collection or not at all.
 */
groupBy?: string, };
