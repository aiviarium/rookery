
/**
 * One outgoing reference (`data.refsFrom`).
 */
export type Reference = { field: string, target: string, 
/**
 * The target no longer exists.
 */
dangling: boolean, title: string | null, icon: string | null, };
