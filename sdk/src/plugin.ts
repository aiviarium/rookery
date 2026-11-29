// A plugin's definition: what its plugin.ts exports, which Rookery evaluates in a sandbox at install
// and stores as it was reviewed.
//
//   import { action, definePlugin, feature, t, ui } from "@rookery/sdk"
//   export default definePlugin({
//     features: [
//       feature("engine", {
//         label: "Docker engine",
//         hostTypes: ["node"],
//         tasks: "tasks/engine.yml",
//         script: "scripts/docker.sh",
//         config: t.struct({ sysbox: ui(t.bool, { label: "Sysbox", default: false }) }),
//         offers: [{ type: "container", label: "Docker container" }],
//         actions: { status: action({ label: "Docker", account: "root", extends: ["status"] }) },
//       }),
//     ],
//   })
//
// A feature's config and its actions' inputs are Sparrow types (the t DSL); the definition carries
// them as the feature's Sparrow facet document. plugin.ts runs with no network, files, processes or
// environment: it declares, it does nothing.
import { Codec, schema } from "@aiviarium/sparrow"
import { annotate, compileFacet, type Desc, type MethodDesc, type StructOf, type Type, t } from "./facet"
import { descriptors, type plugin } from "./generated"

/** What the console draws a field with: rookery.ui.* annotations. */
export interface Ui {
  label?: string
  help?: string
  /** The value a profile gets when it gives none. */
  default?: unknown
  /** The value is a secret: it is delivered with the apply and never shown again. */
  secret?: boolean
  /** The values to pick from, or the name of an action of the same feature whose output lines are the values, offered once the feature is applied. */
  choices?: readonly string[] | string
  group?: string
}

/** The type with rookery.ui.* annotations. */
export function ui<X extends Type<unknown>>(type: X, u: Ui): X {
  const ann: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(u)) if (v !== undefined) ann[`rookery.ui.${k}`] = v
  return annotate(type, ann)
}

/** How a collection keeps a field: rookery.data.* annotations. */
export function data<X extends Type<unknown>>(
  type: X,
  d: { search?: boolean; index?: boolean; unique?: boolean },
): X {
  const ann: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(d)) if (v) ann[`rookery.data.${k}`] = true
  return annotate(type, ann)
}

type Struct = Type<Record<string, unknown>>

/** One action of a feature: a method of its facet, which runs the feature's script with its name. */
export interface Action {
  label: string
  /** What it does, for people. */
  help?: string
  /** Its input, a struct; none takes nothing. */
  input?: Struct
  /** The account it runs as: the agent (the default) or root, which takes manage on the host. */
  account?: "agent" | "root"
  /** A question to confirm before it runs. */
  confirm?: string
  /** The host's built-in operations it adds to, such as status or update. */
  extends?: readonly string[]
  group?: string
  /** It talks to a person through a terminal: its output is a byte stream, not lines. */
  terminal?: boolean
}

/** Declares an action. */
export const action = (a: Action): Action => a

/** A provisioner type a feature offers once applied on a node. */
export type Offer = plugin.Offer

export interface FeatureSpec<C extends Struct = Struct> {
  label: string
  description?: string
  /** The host types a profile may list it on; workstation when absent. */
  hostTypes?: readonly plugin.HostType[]
  /** Features a profile lists before it, as plugin/feature. */
  requires?: readonly string[]
  packages?: readonly string[]
  tasks?: string
  /** The script its actions run, with the action's name as the first argument. */
  script?: string
  units?: readonly string[]
  guide?: string
  /** The values a profile gives it; none takes nothing. */
  config?: C
  offers?: readonly Offer[]
  /** Its actions by name, lowerCamelCase. */
  actions?: Record<string, Action>
}

/** A host feature. */
export interface Feature<C extends Struct = Struct> extends FeatureSpec<C> {
  readonly id: string
}

/** Declares a host feature. */
export function feature<C extends Struct>(id: string, spec: FeatureSpec<C>): Feature<C> {
  return { id, ...spec }
}

/** A collection of rows, each a value of row. */
export interface Collection {
  readonly name: string
  readonly row: Struct
  scope?: plugin.CollectionScope
  history?: boolean
  trash?: boolean
}

/** Declares a collection. */
export function collection<F extends Struct>(
  name: string,
  row: F,
  opts: { scope?: plugin.CollectionScope; history?: boolean; trash?: boolean } = {},
): Collection {
  return { name, row, ...opts }
}

/** A webhook: each delivery enqueues a job of kind job. */
export type Webhook = plugin.WebhookDefinition

export interface PluginSpec {
  features?: readonly Feature[]
  collections?: readonly Collection[]
  webhooks?: readonly Webhook[]
}

/** A plugin's definition, the default export of plugin.ts. */
export interface PluginDefinition extends PluginSpec {
  readonly __rookery: "definition"
}

/** Declares a plugin's definition. */
export function definePlugin(spec: PluginSpec): PluginDefinition {
  return Object.freeze({ __rookery: "definition" as const, ...spec })
}

/** Reports whether a module's default export is a plugin definition. */
export function isDefinition(v: unknown): v is PluginDefinition {
  return typeof v === "object" && v !== null && (v as { __rookery?: unknown }).__rookery === "definition"
}

/** A config value from an earlier version, carried to this one: plugin.ts's optional migrate. */
export type Migrate = (
  feature: string,
  from: string,
  config: Record<string, unknown>,
) => Record<string, unknown>

const named = (d: Desc, name: string): Desc => (d.kind === "struct" ? { ...d, name } : d)

/** The Sparrow facet document of a feature: Config and its actions in the service Actions. */
export function featureFacet(pluginId: string, version: string, f: Feature): Uint8Array {
  const methods: MethodDesc[] = Object.entries(f.actions ?? {}).map(([name, a]) => {
    const ann: Record<string, unknown> = {
      "rookery.ui.label": a.label,
      "rookery.account": a.account ?? "agent",
    }
    if (a.confirm) ann["rookery.confirm"] = a.confirm
    if (a.extends?.length) ann["rookery.extends"] = [...a.extends]
    if (a.group) ann["rookery.ui.group"] = a.group
    return {
      name,
      input: (a.input ?? t.struct({})).desc,
      output: t.string.desc,
      stream: !a.terminal,
      bytes: a.terminal === true,
      level: a.account === "root" ? "manage" : "use",
      doc: a.help,
      annotations: ann,
    }
  })
  const config = named((f.config ?? t.struct({})).desc, "Config")
  return schema.encodeFacet(
    compileFacet(`${pluginId}.${f.id}`, version, "Actions", methods, { Config: config }),
  )
}

const pascal = (s: string) =>
  s
    .split(/[^A-Za-z0-9]+/)
    .filter(Boolean)
    .map((w) => w[0]!.toUpperCase() + w.slice(1))
    .join("")

/** The definition as rookery.plugin's PluginDefinition. */
export function toDefinition(
  pluginId: string,
  version: string,
  def: PluginDefinition,
  migrates: boolean,
): plugin.PluginDefinition {
  const rows: Record<string, Desc> = {}
  const collections = (def.collections ?? []).map((c) => {
    const row = c.row.desc.kind === "struct" && c.row.desc.name ? c.row.desc.name : pascal(c.name)
    rows[row] = named(c.row.desc, row)
    return {
      name: c.name,
      row,
      scope: c.scope ?? "user",
      history: c.history ?? false,
      trash: c.trash ?? false,
    }
  })
  const out: plugin.PluginDefinition = {
    features: (def.features ?? []).map((f) => ({
      id: f.id,
      label: f.label,
      ...(f.description ? { description: f.description } : {}),
      hostTypes: [...(f.hostTypes ?? ["workstation"])],
      requires: [...(f.requires ?? [])],
      packages: [...(f.packages ?? [])],
      ...(f.tasks ? { tasks: f.tasks } : {}),
      ...(f.script ? { script: f.script } : {}),
      units: [...(f.units ?? [])],
      ...(f.guide ? { guide: f.guide } : {}),
      offers: [...(f.offers ?? [])],
      facet: featureFacet(pluginId, version, f),
    })),
    collections,
    webhooks: [...(def.webhooks ?? [])],
    migrates,
  }
  if (collections.length) out.types = schema.encodeFacet(compileFacet(pluginId, version, "", [], rows))
  return out
}

let sandbox: { codec: Codec; facet: schema.Facet } | undefined

/** The codec of rookery.plugin, the sandbox's interface. */
export function sandboxCodec(): { codec: Codec; facet: schema.Facet } {
  if (sandbox) return sandbox
  const b64 = descriptors["rookery.plugin"].facet!
  const facet = schema.decodeFacet(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)))
  sandbox = { codec: new Codec({ ...facet, id: 16 }), facet }
  return sandbox
}

/** The definition encoded as rookery.plugin's PluginDefinition. */
export function encodeDefinition(d: plugin.PluginDefinition): Uint8Array {
  const { codec } = sandboxCodec()
  return codec.encode(codec.typeId("PluginDefinition")!, d)
}

export type { StructOf }
