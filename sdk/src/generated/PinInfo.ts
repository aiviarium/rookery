import type { EntityInfo } from "./EntityInfo";
import type { PinKind } from "./PinKind";

export type PinInfo = { id: string, 
/**
 * The space it is shared in; missing for a personal pin.
 */
spaceId: string | null, kind: PinKind, 
/**
 * An entity's URI, or a view's id.
 */
target: string, path: string, 
/**
 * The space a pinned view opens in.
 */
viewSpace: string | null, title: string, icon: string | null, 
/**
 * The pinned entity as the index knows it now.
 */
entity: EntityInfo | null, };
