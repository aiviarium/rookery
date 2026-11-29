import type { SettingScope } from "./SettingScope";

/**
 * A setting as it resolves for the caller.
 */
export type Setting = { key: string, value: unknown, 
/**
 * Where the value comes from.
 */
scope: SettingScope, };
