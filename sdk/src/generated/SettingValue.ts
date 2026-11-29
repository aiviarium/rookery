import type { SettingScope } from "./SettingScope";

/**
 * The result of `settings.get`: a value of `null`, and no scope, when the plugin has no value or
 * default for the key.
 */
export type SettingValue = { key: string, value: unknown, scope: SettingScope | null, };
