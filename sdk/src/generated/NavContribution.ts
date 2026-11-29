
/**
 * An entry in the sidebar that opens a view.
 */
export type NavContribution = { id: string, title: string, view: string, 
/**
 * What the view is opened with: the path its route's parameters are filled from.
 */
path?: string, icon?: string, 
/**
 * The sidebar section the entry goes into: any plugin's (or the shell's) section id. Entries without
 * one go into a section of their own plugin.
 */
section?: string, order?: number, 
/**
 * The plugin's main entry: the one row the sidebar shows for the plugin by default (its other entries show
 * when the row is expanded). Default: the plugin's first entry by order.
 */
main?: boolean, };
