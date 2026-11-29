
/**
 * A point other plugins contribute to, under `contributes.extensions["<id>"]`.
 */
export type ExtensionPoint = { id: string, description?: string, 
/**
 * A JSON Schema each contribution must match.
 */
schema?: unknown, };
