// @rookery/sdk: a plugin's server half.
//
//   import { definePlugin, t } from "@rookery/sdk"
//   export default definePlugin((rk) => {
//     rk.facet("", (f) =>
//       f.method("greet", { input: t.struct({ name: t.string }), output: t.string }, (ctx, { name }) => `Hello, ${name}`),
//     )
//   })
import type { HostPlugin, Rookery } from "./host/types"

export type { Api, CallOptions } from "./api"
export type { Collection, Condition, Data, Page, Query, Row, SystemFields, Where } from "./data"
export { type ErrorBody, type ErrorDetail, isStatus, RookeryError, type Status } from "./errors"
export { type Infer, type Level, type Optional, type Type, t } from "./facet"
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
export { type Disposable, disposable } from "./types"
export { fromValue, fromValueMap, toValue, toValueMap } from "./value"

/** Declares a plugin's server half. The function runs when the plugin starts; it may return a cleanup function. */
export function definePlugin(activate: (rk: Rookery) => unknown): HostPlugin {
  return Object.freeze({ __rookery: "host" as const, activate })
}
