// A plugin's definition: what its plugin.ts exports, which Rookery evaluates in a sandbox at install
// and stores as it was reviewed.
//
//   import { action, definePlugin, feature, t, ui } from "@rookery/sdk"
//   export default definePlugin({
//     features: [
//       feature("engine", {
//         label: "Docker engine",
//         hostTypes: ["nest"],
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
// them as the feature's Sparrow facet document. Collections' rows, the plugin's settings and its
// types of connection are struct types too, carried in the definition's own facet document.
// plugin.ts runs with no network, files, processes or environment: it declares, it does nothing.
// Its optional exports migrate (feature config values) and migrateData (collections) are code that
// runs at an upgrade.
import { Codec, schema } from "@aiviarium/sparrow"
import { annotate, compileFacet, type Desc, type MethodDesc, type StructOf, type Type, t } from "./facet"
import { descriptors, type plugin } from "./generated"
import type { MigrationTx } from "./migration"
import { toValueMap } from "./value"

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

/**
 * A port on the host's loopback a feature's service listens on. People with use on the host reach it through
 * the hub (Network.connect), such as `rookery forward HOST PORT`; nothing else on the host does.
 */
export type Port = plugin.PortDefinition

/**
 * A program rookeryd keeps running on each host the feature is applied to. It speaks Sparrow on its standard input
 * and output, as the client, and rookeryd publishes the facets it names as host.<id>.svc.<plugin>.<feature>.<name>.
 * Calls reach it with the caller's principal, groups and context. A facet that implements an interface needs that
 * interface's document among the plugin's interfaces.
 */
export interface Service {
  /** The program and its arguments: an absolute path, or a name on the account's PATH. */
  command: readonly string[]
  /** The account it runs as; agent when absent. */
  account?: "agent" | "root"
  /** The facets of its Hello that rookeryd publishes, by name. */
  facets: readonly string[]
}

export interface FeatureSpec<C extends Struct = Struct> {
  label: string
  description?: string
  /** The host types a profile may list it on; workstation when absent. */
  hostTypes?: readonly plugin.HostType[]
  /** The host types it is on by default for in a new profile, or true for all of hostTypes. */
  recommended?: boolean | readonly plugin.HostType[]
  /** Features a profile lists before it, as plugin/feature. */
  requires?: readonly string[]
  packages?: readonly string[]
  tasks?: string
  /** The script its actions run, with the action's name as the first argument. */
  script?: string
  units?: readonly string[]
  guide?: string
  /**
   * Terminal profiles the apply installs on the host, YAML files in the plugin's folder: how rookeryd reads the
   * screen of a program the feature brings as a tree, its states and its actions (Terminals.tree).
   */
  terminalProfiles?: readonly string[]
  /** The values a profile gives it; none takes nothing. */
  config?: C
  offers?: readonly Offer[]
  /** The ports on the host's loopback its services listen on, which callers with use on the host may reach. */
  ports?: readonly Port[]
  /** Its actions by name, lowerCamelCase. */
  actions?: Record<string, Action>
  /** A program rookeryd keeps running while the feature is applied, whose facets it publishes. */
  service?: Service
}

/** A host feature. */
export interface Feature<C extends Struct = Struct> extends FeatureSpec<C> {
  readonly id: string
}

const recommendedOf = (f: Feature): { recommended?: plugin.HostType[] } => {
  const types = f.hostTypes ?? ["workstation"]
  const r = f.recommended === true ? types : f.recommended || []
  return r.length ? { recommended: [...r] } : {}
}

/** Declares a host feature. */
export function feature<C extends Struct>(id: string, spec: FeatureSpec<C>): Feature<C> {
  return { id, ...spec }
}

/**
 * Where a setting's value may be set: rookery.settings.scopes. Without it: global, space, user and member (a person
 * in one space). host (one machine) is only for settings that list it.
 */
export function scopes<X extends Type<unknown>>(
  type: X,
  s: readonly ("global" | "host" | "space" | "user" | "member")[],
): X {
  return annotate(type, { "rookery.settings.scopes": [...s] })
}

/** How a collection's rows are entities: a URI <scheme>://<row id>, titled by one of its fields. */
export type Entity = plugin.EntityDefinition

export interface CollectionOptions {
  scope?: plugin.CollectionScope
  history?: boolean
  trash?: boolean
  entity?: Entity
}

/** A collection of rows, each a value of row. */
export interface Collection extends CollectionOptions {
  readonly name: string
  readonly row: Struct
}

/** Declares a collection. */
export function collection<F extends Struct>(name: string, row: F, opts: CollectionOptions = {}): Collection {
  return { name, row, ...opts }
}

/** A type of connection, <plugin>.<name>: its config is a struct, whose rookery.ui.secret fields are its secrets. */
export interface Connection {
  readonly name: string
  label: string
  config: Struct
  /** Where a connection may be made; all when absent. */
  scopes?: readonly ("global" | "space" | "user")[]
  /** The server half tests a connection. */
  testable?: boolean
}

/** Declares a type of connection. */
export function connection(name: string, c: Omit<Connection, "name">): Connection {
  return { name, ...c }
}

/** A schedule that starts a job of the plugin, by cron or every so many seconds. */
export interface Schedule {
  readonly name: string
  job: string
  cron?: string
  everySecs?: number
  timezone?: string
  missed?: "skip" | "once"
  params?: Record<string, unknown>
  enabled?: boolean
}

/** Declares a schedule. */
export function schedule(name: string, s: Omit<Schedule, "name">): Schedule {
  return { name, ...s }
}

/** A kind of space. */
export type SpaceKind = plugin.SpaceKindDefinition

/** A webhook: each delivery enqueues a job of kind job. */
export type Webhook = plugin.WebhookDefinition

export interface PluginSpec {
  features?: readonly Feature[]
  collections?: readonly Collection[]
  webhooks?: readonly Webhook[]
  /** The plugin's settings: each field is one, <plugin>.<field>, with rookery.ui.* annotations. */
  settings?: Struct
  connections?: readonly Connection[]
  schedules?: readonly Schedule[]
  spaceKinds?: readonly SpaceKind[]
  /**
   * Sparrow interface documents its features' services implement: files in the plugin's folder, each a document in
   * Sparrow's canonical CBOR encoding. The hub holds them while the plugin is enabled.
   */
  interfaces?: readonly string[]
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

/**
 * plugin.ts's optional migrateData: an upgrade from version from runs it before it applies the new
 * collections, which may only grow. Its steps (renameField, dropField and the rest) make the other
 * changes. A failed upgrade runs it again, so it is written to run twice.
 */
export type MigrateData = (tx: MigrationTx, from: string) => Promise<void> | void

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

/** What plugin.ts exports beside its definition. */
export interface Exports {
  migrate: boolean
  migrateData: boolean
}

/** The definition as rookery.plugin's PluginDefinition. */
export function toDefinition(
  pluginId: string,
  version: string,
  def: PluginDefinition,
  exports: Exports,
): plugin.PluginDefinition {
  const types: Record<string, Desc> = {}
  const typeOf = (d: Struct, fallback: string): string => {
    const name = d.desc.kind === "struct" && d.desc.name ? d.desc.name : fallback
    types[name] = named(d.desc, name)
    return name
  }
  const collections = (def.collections ?? []).map((c) => ({
    name: c.name,
    row: typeOf(c.row, pascal(c.name)),
    scope: c.scope ?? "user",
    history: c.history ?? false,
    trash: c.trash ?? false,
    ...(c.entity ? { entity: c.entity } : {}),
  }))
  const connections = (def.connections ?? []).map((c) => ({
    name: c.name,
    label: c.label,
    config: typeOf(c.config, `${pascal(c.name)}Connection`),
    scopes: [...(c.scopes ?? [])],
    testable: c.testable ?? false,
  }))
  const settings = def.settings ? typeOf(def.settings, "Settings") : undefined
  const schedules = (def.schedules ?? []).map(({ params, ...s }) => ({
    ...s,
    params: toValueMap(params ?? {}),
  }))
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
      ...(f.terminalProfiles?.length ? { terminalProfiles: [...f.terminalProfiles] } : {}),
      offers: [...(f.offers ?? [])],
      facet: featureFacet(pluginId, version, f),
      ...(f.ports?.length ? { ports: [...f.ports] } : {}),
      ...(f.service
        ? {
            service: {
              command: [...f.service.command],
              account: f.service.account ?? "agent",
              facets: [...f.service.facets],
            },
          }
        : {}),
      ...recommendedOf(f),
    })),
    collections,
    webhooks: [...(def.webhooks ?? [])],
    migrates: exports.migrate,
    ...(settings ? { settings } : {}),
    connections,
    schedules,
    spaceKinds: [...(def.spaceKinds ?? [])],
    migratesData: exports.migrateData,
    // The sandbox may not read files: Rookery reads each document after evaluating plugin.ts.
    ...(def.interfaces?.length ? { interfaces: def.interfaces.map((file) => ({ file })) } : {}),
  }
  if (Object.keys(types).length)
    out.types = schema.encodeFacet(compileFacet(pluginId, version, "", [], types))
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

export type { StructOf }
