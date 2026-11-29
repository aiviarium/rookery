
/**
 * A clone of a repository on one host, or a git worktree of one, under the host's checkouts
 * folder.
 */
export type Checkout = { 
/**
 * `env://<name>`.
 */
env: string, 
/**
 * The checkout's absolute path.
 */
path: string, 
/**
 * Its folder name under the checkouts folder.
 */
name: string, 
/**
 * Its current branch, absent when its HEAD is detached.
 */
branch?: string, 
/**
 * The commit its HEAD names.
 */
head?: string, 
/**
 * `origin`'s URL.
 */
url?: string, 
/**
 * For a worktree: the checkout it belongs to.
 */
worktreeOf?: string, };
