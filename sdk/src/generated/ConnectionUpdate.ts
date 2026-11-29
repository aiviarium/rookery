
/**
 * `connections.update`: what is given changes. A credential of `""` removes it.
 */
export type ConnectionUpdate = { id: string, name?: string, config?: Record<string, unknown>, credential?: string, };
