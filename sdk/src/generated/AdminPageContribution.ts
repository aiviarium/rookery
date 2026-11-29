
/**
 * A page in the shell's Admin area (`/admin/<id>`), shown to admins only. Its body is one of the plugin's views: a
 * client view, a page one of its services serves (`frame`) or a declared collection view.
 *
 * The kernel refuses anyone but an admin the methods in `rpc` and the collections in `collections`: those are what the
 * page calls and reads, and the list is the declaration that they are for admins (`docs/plugins.md`, "Admin pages").
 * Whatever the page's service does on its own is for the service to guard, with the caller's `admin` in its call
 * context.
 */
export type AdminPageContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, 
/**
 * An icon name of `@rookery/ui`; the first letter of the title shows for one it does not have.
 */
icon?: string, 
/**
 * A view of this plugin (`contributes.views`) in the main slot, without route parameters (not a record page).
 */
view: string, 
/**
 * Methods of `contributes.rpc` only admins may call.
 */
rpc?: Array<string>, 
/**
 * Collections of this plugin only admins may read and write. A collection view's collection is among them. Not
 * the rows of an entity collection, which are reachable by their URI.
 */
collections?: Array<string>, };
