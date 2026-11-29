import type { CollectionWidgetDecl } from "./CollectionWidgetDecl";
import type { FrameDecl } from "./FrameDecl";
import type { WidgetArea } from "./WidgetArea";
import type { WidgetSizes } from "./WidgetSizes";

/**
 * A tile for dashboards and the home screen. The client half registers its component with
 * `rookery.widgets.register(id, ...)`.
 */
export type WidgetContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, description?: string, icon?: string, 
/**
 * Groups the widget in the "Add widget" picker.
 */
category?: string, sizes: WidgetSizes, 
/**
 * A JSON Schema of an object: the widget's settings, edited with a form the shell builds from it.
 */
settings?: Record<string, unknown>, 
/**
 * How often the shell tells the component to refresh what it fetches (`widget.refreshed()`).
 * Data from live queries needs no refresh. Missing means never.
 */
refreshSecs?: number, 
/**
 * Where it can be added. Both when missing.
 */
areas?: Array<WidgetArea>, 
/**
 * The widget is a page one of the plugin's services serves; it needs no client half.
 */
frame?: FrameDecl, 
/**
 * The widget shows a collection view of the plugin: its rows as a list or a table, or how many there are.
 * It needs no client half.
 */
collection?: CollectionWidgetDecl, };
