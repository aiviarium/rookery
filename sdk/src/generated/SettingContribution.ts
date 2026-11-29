import type { SettingScope } from "./SettingScope";
import type { SettingType } from "./SettingType";

/**
 * A typed setting, resolved default ← global ← space ← user. A value the deployment fixes in its
 * configuration wins over all of them.
 */
export type SettingContribution = { 
/**
 * `<plugin>.<name>`.
 */
key: string, title: string, type: SettingType, 
/**
 * Required except for `secret` settings.
 */
default: unknown, description?: string, 
/**
 * The allowed values of an `enum` setting.
 */
enum?: Array<string>, 
/**
 * Where it can be set. All three when missing.
 */
scopes?: Array<SettingScope>, 
/**
 * Shown before the title in the settings view: "Editor ›".
 */
category?: string, 
/**
 * The unit of a number, shown beside its field: "px", "lines".
 */
unit?: string, minimum?: number, maximum?: number, };
