
/**
 * `env.clone`: clones a repository into `<checkouts folder>/<name>`.
 */
export type CheckoutCreate = { env: string, 
/**
 * The address git clones, such as `https://example.test/acme/widgets.git`.
 */
repository: string, 
/**
 * Default: the last segment of the address without `.git`, with anything else as `-`.
 */
name?: string, branch?: string, };
