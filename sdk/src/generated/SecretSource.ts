
/**
 * Where a webhook's secret comes from.
 */
export type SecretSource = { secret: string, } | { connection: string, field?: string, };
