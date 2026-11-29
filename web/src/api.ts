// Typed calls on Rookery's facets, as their interfaces in interfaces/ define them: the types are the ones
// interfaces/internal/gen emits into generated.ts, so a changed interface fails the type check here. Values are
// the codec's JS representation: uuids are strings, timestamps Dates, enums their value names, unions
// { variant, value }.

import type {
  access,
  audit,
  console,
  host,
  hosts,
  Interfaces,
  jobs,
  Level,
  mesh,
  plugins,
  profiles,
  provisioners,
  resources,
  settings,
  users,
  Value,
} from "./generated"
import type { Call, Rpc } from "./rpc"
import { toValueMap } from "./value"

export type {
  ActionInfo,
  ActionResult,
  Argument,
  Endpoint,
  Failure,
  Grant,
  JobRef,
  Level,
  LogItem,
  Precondition,
  Problem,
  Value,
  ValueMap,
} from "./generated"

export type Tone = "neutral" | "info" | "ok" | "warn" | "danger"

export type ConsoleHostState = console.HostState
export type HostSummary = console.HostSummary
export type Overview = console.Overview
export type HostPage = console.HostPage

export type HostType = hosts.HostType
export type HostState = hosts.HostState
export type HostInfo = hosts.HostInfo
export type Invite = hosts.Invite
export type HostInvited = hosts.HostInvited
export type HostEvent = hosts.HostEvent

export type TermSize = host.TermSize
export type HostStatus = host.HostStatus
export type Memory = host.Memory
export type Stats = host.Stats
export type Session = host.Session
export type Screen = host.Screen
export type Output = host.Output
export type FileInfo = host.FileInfo
export type Listing = host.Listing
export type SystemUnit = host.SystemUnit
export type UnitVerb = host.UnitVerb
export type JournalEntry = host.JournalEntry

export type InviteInfo = mesh.InviteInfo
export type CaInfo = mesh.CaInfo
export type CaStatus = mesh.CaStatus
export type CertificateInfo = mesh.CertificateInfo
export type RevokeTarget = mesh.RevokeTarget

export type User = users.User
export type Me = users.Me
export type Group = users.Group
export type GrantList = access.GrantList

export type JobState = jobs.JobState
export type Job = jobs.Job
export type JobEvent = jobs.JobEvent
export type AuditEntry = audit.AuditEntry
export type AuditQuery = Partial<audit.AuditQuery>

export type PluginSource = plugins.PluginSource
export type PluginDefinition = plugins.PluginDefinition
export type FeatureDefinition = plugins.FeatureDefinition
export type PluginInfo = plugins.PluginInfo
export type PluginReview = plugins.PluginReview
export type AcceptedPlugin = plugins.AcceptedPlugin
export type Webhook = plugins.Webhook
export type Setting = settings.Setting

export type Profile = profiles.Profile
export type ProfileDraft = profiles.ProfileDraft
export type FeatureUse = profiles.FeatureUse
export type Catalogue = profiles.Catalogue

export type Detail = provisioners.Detail
export type ProvisionerState = provisioners.ProvisionerState
export type Health = provisioners.Health
export type KindInfo = provisioners.KindInfo
export type ProvisionerDescription = provisioners.ProvisionerDescription
export type ProvisionerType = provisioners.ProvisionerType
export type ProvisionerInfo = provisioners.ProvisionerInfo
export type ResourceState = resources.ResourceState
export type Resource = resources.Resource
export type NewHost = resources.NewHost
export type Created = resources.Created

/** An interface's name, as generated.ts has it. */
export type Iface = keyof Interfaces
/** A method of an interface, as Service.method. */
export type MethodOf<I extends Iface> = keyof Interfaces[I] & string
/** A method's input. */
export type In<I extends Iface, M extends MethodOf<I>> = Interfaces[I][M] extends { input: infer X } ? X : never
/** A method's output: a unary method's result, or one item of a stream. */
export type Out<I extends Iface, M extends MethodOf<I>> = Interfaces[I][M] extends { output: infer X } ? X : never

export const hostFacet = (id: string) => `host.${id.replace(/-/g, "")}`
/** A host's resource for grants. */
export const hostResource = (id: string) => `host://${id.replace(/-/g, "")}`

const none = undefined

/** Rookery's facets, typed by their interfaces. Each group checks nothing itself: errors come back as RpcError. */
export class Api {
  constructor(readonly rpc: Rpc) {}

  has(facet: string): boolean {
    return this.rpc.has(facet)
  }

  /** A unary call on the facet named as its interface. */
  call<I extends Iface, M extends MethodOf<I>>(facet: I, method: M, input: In<I, M>): Promise<Out<I, M>> {
    return this.rpc.call(facet, method, input) as Promise<Out<I, M>>
  }

  /** A unary call on a facet that implements interface I under another name, such as host.<hex>. */
  callAs<I extends Iface, M extends MethodOf<I>>(_iface: I, facet: string, method: M, input: In<I, M>): Promise<Out<I, M>> {
    return this.rpc.call(facet, method, input) as Promise<Out<I, M>>
  }

  /** A call left open, for a stream or byte tokens. */
  open<I extends Iface, M extends MethodOf<I>>(_iface: I, facet: string, method: M, input: In<I, M>): Call {
    return this.rpc.open(facet, method, input)
  }

  readonly console = {
    overview: () => this.call("rookery.console", "Console.overview", null),
    hostPage: (id: string) => this.call("rookery.console", "Console.hostPage", id),
  }

  readonly hosts = {
    list: async (q: { text?: string; limit?: number } = {}) => {
      const out: HostInfo[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.call("rookery.hosts", "Hosts.list", {
          text: q.text || none,
          types: [],
          states: [],
          labels: {},
          limit: q.limit ?? 200,
          after,
        })
        out.push(...page.hosts)
        if (!page.next || (q.limit && out.length >= q.limit)) return out
        after = page.next
      }
    },
    get: (id: string) => this.call("rookery.hosts", "Hosts.get", id),
    invite: (r: { name: string; type: HostType; labels?: Record<string, string>; expiresInMs?: number }) =>
      this.call("rookery.hosts", "Hosts.invite", {
        name: r.name,
        type: r.type,
        features: [],
        labels: r.labels ?? {},
        expiresInMs: r.expiresInMs,
      }),
    update: (id: string, u: { name?: string; labels?: Record<string, string> }) =>
      this.call("rookery.hosts", "Hosts.update", { id, ...u }),
    remove: (id: string) => this.call("rookery.hosts", "Hosts.remove", { id, destroyMachine: false }),
    /** Every host the caller may view as it is, a synced event, then each change. */
    watch: (): Call => this.open("rookery.hosts", "rookery.hosts", "Hosts.watch", { ids: [] }),
    apply: (id: string, check = false) => this.call("rookery.hosts", "Actions.apply", { host: id, check, tags: [] }),
  }

  readonly profiles = {
    get: (host: string) => this.call("rookery.profiles", "Profiles.get", host),
    put: (host: string, base: number, profile: ProfileDraft) =>
      this.call("rookery.profiles", "Profiles.put", { host, base, profile }),
    check: (profile: ProfileDraft, host?: string) => this.call("rookery.profiles", "Profiles.check", { host, profile }),
    catalogue: () => this.call("rookery.profiles", "Profiles.catalogue", null),
  }

  /** One host's own facet. */
  host(id: string) {
    const f = hostFacet(id)
    const c = <M extends MethodOf<"rookery.host">>(method: M, input: In<"rookery.host", M>) =>
      this.callAs("rookery.host", f, method, input)
    return {
      facet: f,
      reachable: () => this.rpc.has(f),
      status: () => c("Host.status", null),
      stats: () => c("Host.stats", null),
      update: () => c("Host.update", null),
      power: (verb: host.PowerVerb, force: boolean) => c("Host.power", { verb, force }),
      sessions: (all: boolean) => c(all ? "Sessions.listAll" : "Sessions.list", null),
      session: (id: string) => c("Sessions.get", id),
      open: (o: { kind: "terminal" | "process"; command?: string[]; size?: TermSize; title?: string }) =>
        c("Sessions.open", { kind: o.kind, command: o.command ?? [], env: {}, size: o.size, title: o.title }),
      openAs: (o: { account: string; size?: TermSize; title?: string }) =>
        c("Sessions.openPrivileged", {
          session: { kind: "terminal", command: [], env: {}, size: o.size, title: o.title },
          account: o.account,
        }),
      screen: (session: string) => c("Sessions.screen", { session, ansi: false }),
      output: (session: string, from?: number) => c("Sessions.output", { session, from }),
      /** Watches a session's output from an offset: the call's result says where it starts and which token it comes on. */
      attach: (session: string, from?: number): Call =>
        this.open("rookery.host", f, "Sessions.attach", { session, from, readOnly: true, input: 2 }),
      write: (session: string, data: Uint8Array) => c("Sessions.write", { session, data }),
      resize: (session: string, size: TermSize) => c("Sessions.resize", { session, size }),
      close: (session: string) => c("Sessions.close", session),
      list: (path: string) => c("Files.list", { path, limit: 500 }),
      read: async (path: string, length = 1 << 20) => {
        const call = this.open("rookery.host", f, "Files.read", { path, length })
        const out = (await call.result()) as host.FileData
        const data = await call.bytes(out.data)
        return { info: out.info, data }
      },
      write_: async (path: string, data: Uint8Array, overwrite: boolean) => {
        const call = this.open("rookery.host", f, "Files.write", { path, data: 1, overwrite })
        await call.sendBytes(1, data, true)
        return (await call.result()) as FileInfo
      },
      remove: (path: string, recursive: boolean) => c("Files.remove", { path, recursive }),
      units: () => c("Units.list", null),
      unit: (name: string) => c("Units.get", name),
      unitAct: (unit: string, verb: UnitVerb) => c("Units.act", { unit, verb }),
      logs: (q: { unit?: string; priority?: number; limit?: number }) =>
        c("Logs.read", { unit: q.unit || none, priority: q.priority, limit: q.limit ?? 200 }),
    }
  }

  readonly mesh = {
    status: () => this.call("rookery.mesh", "Ca.status", null),
    certificates: (q: { expired?: boolean } = {}) =>
      this.call("rookery.mesh", "Ca.certificates", { expired: !!q.expired, limit: 200 }),
    revoke: (target: RevokeTarget, reason?: string) => this.call("rookery.mesh", "Ca.revoke", { target, reason: reason || none }),
    invites: () => this.call("rookery.mesh", "Invites.list", null),
    invite: (r: { name?: string; expiresInMs?: number; uses?: number }) => this.call("rookery.mesh", "Invites.invite", r),
    revokeInvite: (id: string) => this.call("rookery.mesh", "Invites.revoke", id),
  }

  readonly users = {
    me: () => this.call("rookery.users", "Users.me", null),
    list: async (includeDisabled = true) =>
      (await this.call("rookery.users", "Users.list", { includeDisabled, limit: 500 })).users,
    setDisabled: (id: string, disabled: boolean) => this.call("rookery.users", "Users.setDisabled", { id, disabled }),
    groups: () => this.call("rookery.users", "Groups.groups", null),
    createGroup: (name: string, description?: string) =>
      this.call("rookery.users", "Groups.createGroup", { name, description: description || none }),
    deleteGroup: (id: string) => this.call("rookery.users", "Groups.deleteGroup", id),
    members: (id: string) => this.call("rookery.users", "Groups.members", id),
    addMember: (group: string, user: string) => this.call("rookery.users", "Groups.addMember", { group, user }),
    removeMember: (group: string, user: string) => this.call("rookery.users", "Groups.removeMember", { group, user }),
  }

  readonly access = {
    grants: (resource: string) => this.call("rookery.access", "Access.grants", resource),
    grant: (resource: string, principal: string, level: Level) =>
      this.call("rookery.access", "Access.grant", { resource, principal, level }),
    revoke: (resource: string, principal: string) => this.call("rookery.access", "Access.revoke", { resource, principal }),
  }

  readonly jobs = {
    list: async (q: { states?: JobState[]; subject?: string; kinds?: string[]; limit?: number } = {}) =>
      (
        await this.call("rookery.jobs", "Jobs.list", {
          kinds: q.kinds ?? [],
          subject: q.subject || none,
          states: q.states ?? [],
          limit: q.limit ?? 100,
        })
      ).jobs,
    get: (id: string) => this.call("rookery.jobs", "Jobs.get", id),
    log: async (id: string, after?: number) => (await this.call("rookery.jobs", "Jobs.log", { id, after, limit: 1000 })).items,
    watch: (id: string): Call => this.open("rookery.jobs", "rookery.jobs", "Jobs.watch", { id, log: true }),
    cancel: (id: string) => this.call("rookery.jobs", "Jobs.cancel", id),
    retry: (id: string) => this.call("rookery.jobs", "Jobs.retry", id),
  }

  readonly audit = {
    list: async (q: AuditQuery = {}) =>
      (
        await this.call("rookery.audit", "Audit.list", {
          actor: q.actor || none,
          actions: q.actions ?? [],
          subject: q.subject || none,
          failedOnly: !!q.failedOnly,
          limit: q.limit ?? 200,
        })
      ).entries,
  }

  readonly plugins = {
    sources: () => this.call("rookery.plugins", "Sources.list", null),
    addSource: (kind: "folder" | "git", location: string, ref?: string) =>
      this.call("rookery.plugins", "Sources.add", { kind, location, ref: ref || none }),
    removeSource: (id: string) => this.call("rookery.plugins", "Sources.remove", id),
    check: (source?: string) => this.call("rookery.plugins", "Sources.check", { source }),
    accept: (source: string, commit: string, plugins: AcceptedPlugin[]) =>
      this.call("rookery.plugins", "Sources.accept", { source, commit, plugins }),
    list: () => this.call("rookery.plugins", "Plugins.list", null),
    get: (id: string) => this.call("rookery.plugins", "Plugins.get", id),
    review: (source: string, plugins: string[], commit?: string) =>
      this.call("rookery.plugins", "Plugins.review", { source, plugins, commit: commit || none }),
    install: (source: string, plugins: AcceptedPlugin[]) => this.call("rookery.plugins", "Plugins.install", { source, plugins }),
    uninstall: (id: string) => this.call("rookery.plugins", "Plugins.uninstall", id),
    setEnabled: (plugin: string, enabled: boolean) => this.call("rookery.plugins", "Plugins.setEnabled", { plugin, enabled }),
    webhooks: () => this.call("rookery.plugins", "Webhooks.list", null),
    setWebhookSecret: (plugin: string, name: string, secret: Uint8Array) =>
      this.call("rookery.plugins", "Webhooks.setSecret", { plugin, name, secret }),
  }

  readonly provisioners = {
    types: () => this.call("rookery.provisioners", "Provisioners.types", null),
    list: () => this.call("rookery.provisioners", "Provisioners.list", null),
    register: (name: string, facet: string, settings: Record<string, unknown>, secrets: Record<string, Uint8Array> = {}) =>
      this.call("rookery.provisioners", "Provisioners.register", {
        name,
        facet,
        settings: toValueMap(settings),
        secrets,
      }),
    rename: (id: string, name: string) => this.call("rookery.provisioners", "Provisioners.update", { id, name }),
    remove: (id: string) => this.call("rookery.provisioners", "Provisioners.remove", id),
    check: (id: string) => this.call("rookery.provisioners", "Provisioners.check", { id, settings: {} }),
  }

  readonly resources = {
    list: async (q: { provisioner?: string; host?: string } = {}) => {
      const out: Resource[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.call("rookery.resources", "Resources.list", {
          provisioner: q.provisioner || none,
          host: q.host || none,
          limit: 200,
          after,
        })
        out.push(...page.resources)
        if (!page.next || page.resources.length === 0) return out
        after = page.next
      }
    },
    get: (id: string) => this.call("rookery.resources", "Resources.get", id),
    create: (r: { name: string; kind: string; provisioner: string; arguments: Record<string, unknown>; host?: NewHost }) =>
      this.call("rookery.resources", "Resources.create", {
        name: r.name,
        kind: r.kind,
        provisioner: r.provisioner,
        arguments: toValueMap(r.arguments),
        secrets: [],
        host: r.host,
      }),
    destroy: (id: string) => this.call("rookery.resources", "Resources.destroy", id),
    setPower: (id: string, state: "running" | "stopped") => this.call("rookery.resources", "Resources.setPower", { id, state }),
    refresh: (id: string) => this.call("rookery.resources", "Resources.refresh", id),
    exec: (id: string, command: string) =>
      this.call("rookery.resources", "Resources.act", { id, action: "exec", arguments: toValueMap({ command }) }),
  }

  readonly settings = {
    list: (namespace: string) => this.call("rookery.settings", "Settings.list", { namespace }),
    set: (namespace: string, key: string, value: Value) =>
      this.call("rookery.settings", "Settings.set", { namespace, key, scope: "global", value }),
    reset: (namespace: string, key: string) =>
      this.call("rookery.settings", "Settings.reset", { namespace, key, scope: "global" }),
  }
}
