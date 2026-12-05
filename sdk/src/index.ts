// @rookery/sdk: a plugin's definition (plugin.ts, see ./plugin) and its server half.
//
//   import { defineServer, t } from "@rookery/sdk"
//   export default defineServer((rk) => {
//     rk.facet("", (f) =>
//       f.method("greet", { input: t.struct({ name: t.string }), output: t.string }, (ctx, { name }) => `Hello, ${name}`),
//     )
//   })
import type { HostPlugin, Rookery } from "./host/types"

export type { Api, CallOptions } from "./api"
export type { Collection, Condition, Data, Page, Query, Row, SystemFields, Where } from "./data"
export { type ErrorBody, type ErrorDetail, isStatus, RookeryError, type Status } from "./errors"
export {
  type Annotations,
  annotate,
  type Infer,
  type Level,
  type Optional,
  type Removed,
  type Type,
  t,
} from "./facet"
export type * from "./generated"
export type {
  Ctx,
  FacetBuilder,
  FacetOptions,
  HostPlugin,
  Job,
  JobOptions,
  JobRun,
  Jobs,
  Logger,
  LogLevel,
  MethodSpec,
  Rookery,
  Storage,
  StorageOptions,
} from "./host/types"
export { isHostPlugin } from "./host/types"
export type { MigrationTx } from "./migration"
export {
  type Action,
  action,
  type Collection as CollectionSpec,
  type CollectionOptions,
  type Connection as ConnectionSpec,
  collection,
  connection,
  data,
  definePlugin,
  type Entity,
  type Feature,
  type FeatureSpec,
  feature,
  type Migrate,
  type MigrateData,
  type Offer,
  type PluginDefinition,
  type PluginSpec,
  type Port,
  type Schedule,
  type Service,
  type SpaceKind,
  schedule,
  scopes,
  type Ui,
  ui,
  type Webhook,
} from "./plugin"
export { makeSettings, type Settings, type SettingsAt } from "./settings"
export { type Disposable, disposable } from "./types"
export { fromValue, fromValueMap, toValue, toValueMap } from "./value"

/** Declares a plugin's server half. The function runs when the plugin starts; it may return a cleanup function. */
export function defineServer(activate: (rk: Rookery) => unknown): HostPlugin {
  return Object.freeze({ __rookery: "host" as const, activate })
}
