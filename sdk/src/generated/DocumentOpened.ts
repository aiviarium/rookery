import type { DocumentInfo } from "./DocumentInfo";

export type DocumentOpened = { stream: number, document: DocumentInfo, 
/**
 * The caller may only view: updates it sends are refused with an auth message and dropped.
 */
readOnly: boolean, };
