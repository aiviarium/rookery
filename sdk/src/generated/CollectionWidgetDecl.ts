import type { WidgetLayout } from "./WidgetLayout";

/**
 * A widget that shows the rows of a collection view of the plugin (docs/platform-split.md, "Declared views"): the
 * view's collection, columns, sort and filter, as the signed-in user reads them. A person can point an instance
 * at one of their saved views of it, or a shared one, in the widget's settings.
 */
export type CollectionWidgetDecl = { 
/**
 * A view of this plugin that has a `collection`.
 */
view: string, layout: WidgetLayout, 
/**
 * The most rows shown. Default: what fits the widget's height.
 */
limit?: number, };
