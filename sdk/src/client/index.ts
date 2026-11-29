// @rookery/sdk/client: a plugin's client half, which Rookery builds into one signed ES module that
// the console loads beside the plugin's facet. It calls the plugin's facets and the platform's
// through the console's session, with the generated types.
//
//   import { defineClient } from "@rookery/sdk/client"
//   export default defineClient((rk) => { ... })

export { type ErrorDetail, RookeryError, type Status } from "../errors"
export type * from "../generated"
export type { Disposable } from "../types"

/** What a client half is given when the console loads it. */
export interface ClientRookery {
  /** The plugin's id. */
  readonly id: string
  /** Aborted when the console unloads the plugin. */
  readonly signal: AbortSignal
}

export interface ClientPlugin {
  readonly __rookery: "client"
  readonly activate: (rk: ClientRookery) => unknown
}

/** Declares a plugin's client half. */
export function defineClient(activate: (rk: ClientRookery) => unknown): ClientPlugin {
  return Object.freeze({ __rookery: "client" as const, activate })
}
