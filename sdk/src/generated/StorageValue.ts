
/**
 * The result of `storage.get`: a value of `null` at revision 0 when nothing is stored.
 */
export type StorageValue = { key: string, value: unknown, revision: number, updatedAt: string | null, };
