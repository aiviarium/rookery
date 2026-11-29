
/**
 * `users.search`: people whose name starts with words, or whose email is the text, to share a
 * resource with. Only admins see emails.
 */
export type UserSearch = { 
/**
 * The resource the caller shares, which they hold manage on; not a person (`user://`).
 */
resource: string, text: string, limit?: number, };
