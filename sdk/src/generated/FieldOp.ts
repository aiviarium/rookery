
/**
 * Atomic field operations, validated against the manifest's field types.
 */
export type FieldOp = { "inc": number } | { "add": Array<string> } | { "remove": Array<string> };
