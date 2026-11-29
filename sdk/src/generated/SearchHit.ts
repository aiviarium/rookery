import type { EntityInfo } from "./EntityInfo";

export type SearchHit = { entity: EntityInfo, rank: number, 
/**
 * The title matched; otherwise the text indexed with the entity did.
 */
titleMatch: boolean, 
/**
 * The caller opened it lately.
 */
recent: boolean, };
