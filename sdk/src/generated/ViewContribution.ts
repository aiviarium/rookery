import type { CollectionViewDecl } from "./CollectionViewDecl";
import type { FrameDecl } from "./FrameDecl";
import type { RecordViewDecl } from "./RecordViewDecl";
import type { Slot } from "./Slot";

/**
 * UI mounted by the shell in a slot. The client half registers the component under the same id.
 */
export type ViewContribution = { 
/**
 * `<plugin>.<name>`. Its URLs are the plugin's `routes` for it; one without a route is at
 * `/<namespace>/<name>/…`.
 */
id: string, title: string, slot: Slot, icon?: string, description?: string, 
/**
 * The view is a page one of the plugin's services serves, so it needs no client half.
 */
frame?: FrameDecl, 
/**
 * The view shows the rows of one of the plugin's collections as a table or a list, rendered by the shell
 * from the collection's fields; it needs no client half.
 */
collection?: CollectionViewDecl, 
/**
 * The view is the page of one row of one of the plugin's collections, rendered by the shell from the
 * collection's fields and `display` (the record page); it needs no client half. Its route's last parameter
 * is the row's id.
 */
record?: RecordViewDecl, };
