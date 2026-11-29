// The facets of the extension host's pipe session with rookery serve. The host publishes
// rookery.ext (what Go asks of it), each active plugin's facets, and the built-ins' facets; Go serves
// rookery.exthost (what the host tells Go) and the platform's facets. platform/exthost defines the
// same shapes on the Go side; keep the two in step.
import {
  type Facet,
  FacetBuilder,
  field,
  list,
  mapOf,
  optionalField,
  stream,
  T,
  variant,
} from "@aiviarium/sparrow"
import type { Registration } from "@rookery/sdk/runtime/host"

/** The metadata key of the token Go issued: it names the plugin, and the person a call serves. */
export const TOKEN = "rookery.token"
/** The metadata key of the person a relayed call serves, user:<sub>, for the handler's ctx. */
export const PRINCIPAL = "rookery.principal"

/** The control facet's name, and its version. */
export const EXT = "rookery.ext"
export const EXT_VERSION = "1.0.0"
/** Go's facet for the host. */
export const EXTHOST = "rookery.exthost"

/** Adds the core Value union and ValueMap to a facet, with the ids every Rookery facet uses. */
export function addValue(b: FacetBuilder): { value: number; map: number } {
  const value = 79
  const map = 80
  b.union(
    "Value",
    [
      variant("null", T.unit),
      variant("bool", T.bool),
      variant("int", T.int),
      variant("float", T.float64),
      variant("text", T.string),
      variant("bytes", T.bytes),
      variant("time", T.timestamp),
      variant("uuid", T.uuid),
      variant("list", list(value)),
      variant("map", map),
    ],
    { id: value },
  )
  b.alias("ValueMap", mapOf(T.string, value), { id: map })
  return { value, map }
}

/** rookery.ext: activating plugins, running their jobs and transform steps. */
export function extFacet(id: number): Facet {
  const b = new FacetBuilder(EXT, EXT_VERSION, { id })
  const { value } = addValue(b)
  const activate = b.struct("Activate", [
    field("plugin", T.string),
    field("dir", T.string),
    field("manifest", T.string), // plugin.json, as JSON
    field("token", T.string), // the plugin's own token, for calls that serve no one
  ])
  const activated = b.struct("Activated", [field("facets", list(T.string))])
  const job = b.struct("JobCall", [
    field("plugin", T.string),
    field("kind", T.string),
    field("id", T.string),
    field("attempt", T.uint),
    field("maxAttempts", T.uint),
    optionalField("subject", T.string),
    field("params", value),
    field("token", T.string),
  ])
  const transform = b.struct("Transform", [
    field("plugin", T.string),
    field("dir", T.string),
    field("name", T.string),
    field("migration", T.string),
    field("token", T.string),
  ])
  const state = b.struct("PluginState", [field("plugin", T.string), field("facets", list(T.string))])
  const s = b.service("Ext")
  s.method("activate", activate, activated)
  s.method("deactivate", T.string, T.unit)
  s.method("job", job, value)
  s.method("transform", transform, T.unit)
  s.method("status", T.unit, list(state), { idempotent: true })
  return b.build()
}

/** The facet name of a plugin, or of one of its services. */
export function pluginFacetName(plugin: string, service?: string): string {
  return service ? `rookery.p.${plugin}.${service}` : `rookery.p.${plugin}`
}

/**
 * A plugin's facets from what its host half registered: rookery.p.<plugin> with services Rpc and
 * Commands, and rookery.p.<plugin>.<service> for each service it provides. Params and results are
 * Values; a streaming service method answers with a stream of them. An rpc of level admin carries the
 * annotation rookery.level = "admin", which Rookery enforces before it relays a call.
 */
export function pluginFacets(
  plugin: string,
  version: string,
  regs: Registration[],
  id: (name: string) => number,
): Facet[] {
  const valid = /^\d+\.\d+\.\d+/.test(version) ? version : "0.0.0"
  const out: Facet[] = []
  const main = new FacetBuilder(pluginFacetName(plugin), valid, { id: id(pluginFacetName(plugin)) })
  const { value } = addValue(main)
  const rpcs = regs.filter((r) => r.kind === "rpc").sort(byKey)
  const commands = regs.filter((r) => r.kind === "command").sort(byKey)
  if (rpcs.length > 0) {
    const s = main.service("Rpc")
    for (const r of rpcs) {
      s.method(r.key, value, value, {
        annotations: {
          "rookery.level": r.level ?? "own",
          ...(r.description ? { "sparrow.doc": r.description } : {}),
        },
      })
    }
  }
  if (commands.length > 0) {
    const s = main.service("Commands")
    for (const r of commands) s.method(r.key, value, value)
  }
  out.push(main.build())
  for (const r of regs.filter((r) => r.kind === "service").sort(byKey)) {
    const name = pluginFacetName(plugin, r.key)
    const b = new FacetBuilder(name, valid, { id: id(name) })
    const v = addValue(b).value
    const s = b.service(r.key)
    for (const [method, m] of Object.entries(r.methods ?? {}).sort(([a], [c]) => (a < c ? -1 : 1))) {
      s.method(method, v, m.stream ? stream(v) : v)
    }
    out.push(b.build())
  }
  return out
}

function byKey(a: Registration, b: Registration): number {
  return a.key < b.key ? -1 : a.key > b.key ? 1 : 0
}
