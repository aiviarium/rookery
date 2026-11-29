import type { ActionDecl } from "./ActionDecl";
import type { DisplaySection } from "./DisplaySection";
import type { RelatedDecl } from "./RelatedDecl";

/**
 * How a collection's rows show in generic views of rows (an inline database as a table, a board or a
 * list): which fields are columns, which one a board groups by, how a row opens. The views query the
 * collection with the ordinary data calls, so its scope and access rules apply as for any client.
 */
export type CollectionDisplay = { 
/**
 * What pickers call it: "Issues".
 */
title: string, description?: string, icon?: string, 
/**
 * The field that names a row (the first column, a card's title). Default: the entity's title field.
 */
primary?: string, 
/**
 * The fields offered as columns, in order. Default: every field that is not `json` or `richtext`.
 */
fields?: Array<string>, 
/**
 * An `enum` field a board groups by unless the view picks another; dragging a card between columns
 * writes it.
 */
status?: string, 
/**
 * The view a row opens in, with the row's id as its path. Default: the entity's own view.
 */
view?: string, 
/**
 * Rows can be added from a view: an insert with the primary field and the values of the group.
 */
create: boolean, 
/**
 * A filter (`where`) every query of a view adds, for rows the collection does not want shown.
 */
filter?: Record<string, unknown>, 
/**
 * What a person can do with the rows: commands and field changes, in the row menu, the bulk bar and the
 * view's menu of every declared view of the collection.
 */
actions?: Array<ActionDecl>, 
/**
 * Field order and grouping on the record page: titled groups of fields. The fields no section names follow in
 * the order of the collection. No columns, tabs or nesting.
 */
sections?: Array<DisplaySection>, 
/**
 * Lists of rows that reference this record, on its page.
 */
related?: Array<RelatedDecl>, };
