import type { ActionDetail } from "./ActionDetail";

/**
 * An action on a collection's rows (docs/platform-split.md, "Declared views"): the bare id of a command, or an
 * object with more.
 */
export type ActionDecl = string | ActionDetail;
