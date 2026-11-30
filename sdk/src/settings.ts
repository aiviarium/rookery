// A plugin's own settings, read as they resolve for whom a call serves: through the layers default, global, the
// machine, the spaces from the outermost in, the person, the person in the space (rookery.settings).

import type { Api } from "./api"
import type { settings } from "./generated"
import { fromValue } from "./value"

/** Where to resolve a setting: in a space, on a machine, or neither. */
export interface SettingsAt {
  space?: string
  host?: string
}

/** The plugin's settings, as the person the call serves sees them. */
export interface Settings {
  /** A setting's value: key is the field's name, or <plugin>.<field>. undefined when none is set, or for a secret. */
  get<T = unknown>(key: string, at?: SettingsAt): Promise<T | undefined>
  /** Every setting of the plugin, by its field's name. */
  all(at?: SettingsAt): Promise<Record<string, unknown>>
}

/** The plugin's settings; at, such as the call's space, applies to reads that name no place of their own. */
export function makeSettings(api: Api, plugin: string, defaultAt?: SettingsAt): Settings {
  const full = (key: string) => (key.startsWith(`${plugin}.`) ? key : `${plugin}.${key}`)
  const where = (given?: SettingsAt) => {
    const at = given ?? defaultAt
    return {
      ...(at?.space ? { space: at.space } : {}),
      ...(at?.host ? { host: at.host } : {}),
    }
  }
  return Object.freeze({
    async get<T>(key: string, at?: SettingsAt) {
      const s = await api.settings.get({
        namespace: plugin,
        key: full(key),
        ...where(at),
      } as settings.SettingKey)
      return (s.value === undefined ? undefined : fromValue(s.value)) as T | undefined
    },
    async all(at?: SettingsAt) {
      const out: Record<string, unknown> = {}
      for (const s of await api.settings.list({ namespace: plugin, ...where(at) } as settings.SettingsQuery))
        out[s.key.startsWith(`${plugin}.`) ? s.key.slice(plugin.length + 1) : s.key] =
          s.value === undefined ? undefined : fromValue(s.value)
      return out
    },
  })
}
