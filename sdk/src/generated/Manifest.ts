import type { Activation } from "./Activation";
import type { AppManifest } from "./AppManifest";
import type { AppServiceDecl } from "./AppServiceDecl";
import type { Contributes } from "./Contributes";
import type { DatabaseDecl } from "./DatabaseDecl";
import type { ExtensionPoint } from "./ExtensionPoint";
import type { Provides } from "./Provides";

export type Manifest = { id: string, name: string, version: string, apiVersion: string, description?: string, 
/**
 * The host half's entry, relative to the plugin folder.
 */
host?: string, 
/**
 * The client half's entry, relative to the plugin folder.
 */
client?: string, 
/**
 * A stylesheet loaded with the client half, in the `plugins` CSS layer.
 */
styles?: string, 
/**
 * Plugins that activate before this one and whose services it may call, by id, each with the semver
 * range of versions it works with. One that is missing or out of range keeps this plugin from loading.
 */
dependencies: Record<string, string>, 
/**
 * Like `dependencies`, but one that is missing or out of range is simply not there.
 */
optionalDependencies: Record<string, string>, 
/**
 * The interface module (`interface.ts`): the plugin's services and events, declared with
 * `defineInterface`. The extension host writes `interface.json` and `interface.d.ts` from it.
 */
interface?: string, provides: Provides, extensionPoints: Array<ExtensionPoint>, activate: Activation, 
/**
 * The first URL segment the plugin's routes live under (`/<namespace>/…`). The plugin id when missing.
 */
namespace?: string, contributes: Contributes, 
/**
 * Servers the plugin ships with (docs/apps.md, "App services").
 */
services?: Array<AppServiceDecl>, 
/**
 * The plugin is also an app of its own: what app mode (`rookery serve|dev --app DIR`) shows it as.
 */
app?: AppManifest, 
/**
 * Raw SQL: the plugin runs SQL under its own Postgres role (docs/data.md, "Raw SQL"). Without it the
 * plugin gets no role, no views and no schema.
 */
database?: DatabaseDecl, };
