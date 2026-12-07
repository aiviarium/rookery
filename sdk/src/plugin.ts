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
//         actions: { status: action({ label: "Docker engine", account: "root", role: "status", result: "status" }) },
//       }),
//     ],
//   })
//
// A feature's config and its actions' inputs are Sparrow types (the t DSL); the definition carries
// them as the feature's Sparrow facet document.
// plugin.ts runs with no network, files, processes or environment: it declares, it does nothing.
// Its optional export migrate (feature config values) is code that runs at an upgrade.
import { Codec, schema } from "@aiviarium/sparrow"
import { annotate, compileFacet, type Desc, type MethodDesc, type StructOf, type Type, t } from "./facet"
import { descriptors, type plugin } from "./generated"

/** What the console draws a field with: rookery.ui.* annotations. */
export interface Ui {
  label?: string
  help?: string
  /** The value a profile gets when it gives none. */
  default?: unknown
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

type Struct = Type<Record<string, unknown>>

/** What a package selection offers: its sources, its defaults and its catalogue groups. */
export interface PackagesSpec {
  label: string
  help?: string
  /** The sources its ids come from. */
  sources: readonly ("apt" | "npm" | "pipx" | "recipe")[]
  /** The plugin's own packages: what a profile gets when it gives none. */
  defaults?: readonly string[]
  /** The catalogue groups to show first. */
  groups?: readonly string[]
}

/**
 * A config field that selects packages: the plugin's defaults plus what a profile adds minus what it removes,
 * worked out at apply, and the plugin's tasks read it as rookery_<plugin>_<field>.
 */
export function packages(spec: PackagesSpec): Struct {
  const field = ui(t.struct({ add: t.list(t.string), remove: t.list(t.string) }), {
    label: spec.label,
    help: spec.help,
    default: { add: [], remove: [] },
  })
  const ann: Record<string, unknown> = { sources: [...spec.sources], defaults: [...(spec.defaults ?? [])] }
  if (spec.groups) ann.groups = [...spec.groups]
  return annotate(field, { "rookery.ui.packages": ann })
}

/** The value an action answers instead of lines. */
export type ResultKind = "status" | "table" | "link"

/** The result kinds' types: status, table and link. */
export const results = {
  status: t.struct(
    {
      state: t.enum(["ok", "warning", "error", "off"] as const, { name: "StatusState" }),
      summary: t.string,
      details: t.list(t.struct({ label: t.string, value: t.string }, { name: "StatusDetail" })),
    },
    { name: "StatusResult" },
  ),
  table: t.struct({ columns: t.list(t.string), rows: t.list(t.list(t.string)) }, { name: "TableResult" }),
  link: t.struct({ url: t.string, label: t.string }, { name: "LinkResult" }),
} as const satisfies Record<ResultKind, Type<unknown>>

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
  /** The typed result its method answers instead of lines; with it, the method is unary and its script prints one JSON document of that shape. */
  result?: ResultKind
  /** What the action is to a client: the feature's state, who is signed in, the sign-in itself, or the tool's update. */
  role?: "status" | "account" | "signIn" | "update"
  /** It stays callable, such as for a field's choices, and is not listed as an action. */
  hidden?: boolean
  group?: string
  /** It talks to a person through a terminal: its output is a byte stream, not lines. */
  terminal?: boolean
  /** It takes long enough to run as a server job (rookery.job: true), rather than as the caller's call. */
  job?: boolean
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
  /**
   * The hub's interfaces it calls, by name, optionally with a major version (name@2). rookeryd offers it each hub facet
   * that implements one, under the hub facet's name, and passes its calls on as the host's node.
   */
  uses?: readonly string[]
}

/** A secret a feature declares: a value kept sealed apart from the profile. */
export interface FeatureSecret {
  /** Its name, which names its task variable rookery_<plugin>_<name>: lowercase letters, digits and _, up to 20 per feature. */
  name: string
  /** Its name for people. */
  label: string
  /** What it is for, for people. */
  help?: string
  /** A path on the host to write the value to, ~ being the agent's home. */
  file?: string
  /** The file's mode when it names one; 0600 when absent. */
  mode?: string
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
  /** The values a profile gives it; none takes nothing. */
  config?: C
  /** The secrets it declares, set apart from its config. */
  secrets?: Record<string, { label: string; help?: string; file?: string; mode?: string }>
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

export interface PluginSpec {
  features?: readonly Feature[]
  /**
   * Sparrow interface documents its features' services implement: files in the plugin's folder, each a document in
   * Sparrow's canonical CBOR encoding. They go to a host with each feature that has a service,
   * and the host brings them to the hub with the service's facets.
   */
  interfaces?: readonly string[]
  /**
   * The file in its folder that holds the entries it adds to the package catalogue, {"entries": [...]},
   * read when it is installed.
   */
  catalogue?: string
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

const resultKinds = new Set<string>(["status", "table", "link"])
const roles = new Set<string>(["status", "account", "signIn", "update"])

/** The Sparrow facet document of a feature: Config and its actions in the service Actions. */
export function featureFacet(pluginId: string, version: string, f: Feature): Uint8Array {
  const roleOf = new Map<string, string>()
  const methods: MethodDesc[] = Object.entries(f.actions ?? {}).map(([name, a]) => {
    if (a.result !== undefined && !resultKinds.has(a.result)) {
      throw new TypeError(
        `action ${name}: ${JSON.stringify(a.result)} is not a result kind, status, table or link`,
      )
    }
    if (a.result && a.terminal) {
      throw new TypeError(`action ${name}: a result and a terminal cannot be used together`)
    }
    if (a.job && (a.result || a.terminal)) {
      throw new TypeError(`action ${name}: a job cannot have a result or a terminal`)
    }
    if (a.role !== undefined && !roles.has(a.role)) {
      throw new TypeError(
        `action ${name}: ${JSON.stringify(a.role)} is not a role, status, account, signIn or update`,
      )
    }
    if (a.role) {
      if (roleOf.has(a.role)) {
        throw new TypeError(
          `feature ${pluginId}.${f.id}: the actions ${roleOf.get(a.role)} and ${name} both have the role ${a.role}`,
        )
      }
      roleOf.set(a.role, name)
      if ((a.role === "status" || a.role === "account") && a.result !== "status") {
        throw new TypeError(`action ${name}: the ${a.role} role needs the status result`)
      }
    }
    const ann: Record<string, unknown> = {
      "rookery.ui.label": a.label,
      "rookery.account": a.account ?? "agent",
    }
    if (a.confirm) ann["rookery.confirm"] = a.confirm
    if (a.result) ann["rookery.ui.result"] = a.result
    if (a.role) ann["rookery.role"] = a.role
    if (a.job) ann["rookery.job"] = true
    if (a.hidden) ann["rookery.ui.hidden"] = true
    if (a.group) ann["rookery.ui.group"] = a.group
    const result = a.result ? results[a.result] : undefined
    return {
      name,
      input: (a.input ?? t.struct({})).desc,
      output: result ? result.desc : t.string.desc,
      stream: !result && !a.terminal,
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

/** What plugin.ts exports beside its definition. */
export interface Exports {
  migrate: boolean
}

/**
 * What the platform kept for plugins and Rookery does not: a definition or a plugin.ts that still
 * declares one is refused (plugins.platform_parts). Old plugins declared them with builders the SDK
 * no longer has, so they are looked for by name.
 */
export function platformParts(def: object, exports: Record<string, unknown>): string[] {
  const d = def as Record<string, unknown>
  const got = ["collections", "settings", "spaceKinds"].filter((k) => d[k] !== undefined)
  if (exports.migrateData !== undefined) got.push("migrateData")
  return got
}

/** The definition as rookery.plugin's PluginDefinition. */
export function toDefinition(
  pluginId: string,
  version: string,
  def: PluginDefinition,
  exports: Exports,
): plugin.PluginDefinition {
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
      ...(f.secrets
        ? {
            secrets: Object.entries(f.secrets).map(([name, s]) => ({
              name,
              label: s.label,
              ...(s.help ? { help: s.help } : {}),
              ...(s.file ? { file: s.file } : {}),
              ...(s.mode ? { mode: s.mode } : {}),
            })),
          }
        : {}),
      ...(f.ports?.length ? { ports: [...f.ports] } : {}),
      ...(f.service
        ? {
            service: {
              command: [...f.service.command],
              account: f.service.account ?? "agent",
              facets: [...f.service.facets],
              ...(f.service.uses?.length ? { uses: [...f.service.uses] } : {}),
            },
          }
        : {}),
      ...recommendedOf(f),
    })),
    migrates: exports.migrate,
    // The sandbox may not read files: Rookery reads each document after evaluating plugin.ts.
    ...(def.interfaces?.length ? { interfaces: def.interfaces.map((file) => ({ file })) } : {}),
    // Likewise its package catalogue, whose entries Rookery reads from the file after evaluating it.
    ...(def.catalogue ? { catalogue: { file: def.catalogue } } : {}),
  }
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
