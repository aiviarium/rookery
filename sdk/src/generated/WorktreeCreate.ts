
/**
 * `env.worktree`: a git worktree of a checkout, on a new branch, at
 * `<checkouts folder>/<name>`.
 */
export type WorktreeCreate = { env: string, 
/**
 * The checkout's path, inside the host's checkouts folder.
 */
checkout: string, 
/**
 * The branch to make, in the checkout.
 */
branch: string, 
/**
 * What the branch starts from. Default: the checkout's HEAD.
 */
base?: string, 
/**
 * Default: `<checkout name>-<branch>`, with `/` as `-`.
 */
name?: string, };
