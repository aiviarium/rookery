import type { ClientInfo } from "./ClientInfo";
import type { ErrorBody } from "./ErrorBody";
import type { Manifest } from "./Manifest";
import type { PluginState } from "./PluginState";

export type PluginInfo = { id: string, state: PluginState, error?: ErrorBody, 
/**
 * Missing when the manifest is invalid.
 */
manifest?: Manifest, client?: ClientInfo, 
/**
 * Its package, `GROUP/ID`, and its version, from `package.kdl`.
 */
package?: string, version?: string, 
/**
 * `shipped`, `registry`, `git` or `file`, and the registry, repository or file it came from.
 */
origin?: string, source?: string, 
/**
 * It still has a `rookery.json`, read as a `plugin.json` with host features and provisioners.
 */
legacy?: boolean, 
/**
 * Its name and summary from `package.kdl`, where it is on the server, and why Rookery does not use it.
 */
label?: string, description?: string, dir?: string, problem?: string, 
/**
 * Its host features and provisioners as the host core reads them.
 */
features?: unknown[], provisioners?: unknown[], installedAt?: string, updatedAt?: string, };
