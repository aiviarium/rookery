
/**
 * `env.removeCheckout`: removes a checkout, or a worktree through `git worktree remove`.
 */
export type CheckoutRemove = { env: string, path: string, 
/**
 * Remove it with its changes.
 */
force?: boolean, };
