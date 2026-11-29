import type { PrincipalKind } from "./PrincipalKind";

/**
 * Who acts.
 */
export type Principal = { kind: PrincipalKind, id: string, };
