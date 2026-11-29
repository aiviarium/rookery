import type { EntityText } from "./EntityText";

export type EntityTextList = { texts: Array<EntityText>, 
/**
 * URIs that do not exist, that the caller may not read, or whose owner gives no text.
 */
missing: Array<string>, };
