// Typed calls on Rookery's facets, as their interfaces in interfaces/ define them: the types are the ones
// interfaces/internal/gen emits into generated.ts, so a changed interface fails the type check here. Values are
// the codec's JS representation: uuids are strings, timestamps Dates, enums their value names, unions
// { variant, value }.

import type {
  access,
  audit,
  blobs,
  console,
  host,
  hosts,
  Interfaces,
  jobs,
  Level,
  machines,
  mesh,
  plugins,
  profiles,
  provisioners,
  release,
  secrets,
  services,
  settings,
  spaces,
  users,
  Value,
} from "./generated"
import type { Call, Rpc } from "./rpc"
import { toValueMap } from "./value"

export type {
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

export type Setting = settings.Setting
export type SettingLayer = settings.SettingLayer
export type SettingScope = settings.Scope
export type SettingNamespace = settings.SettingNamespace
export type Space = spaces.SpaceInfo
export type SpaceKind = spaces.SpaceKind
/** Where settings are read: in a space, on a machine. */
export interface SettingPlace {
  space?: string
  host?: string
}
/** One layer to write at. */
export interface SettingLayerRef {
  scope: SettingScope
  space?: string
  host?: string
}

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
export type Release = release.Release
export type ServerSshKey = hosts.ServerSshKey
export type SshHostKey = hosts.SshHostKey
export type HostAddRequest = hosts.HostAddRequest
export type HostAdded = hosts.HostAdded

export type TermSize = host.TermSize
export type HostStatus = host.HostStatus
export type ForwardPort = host.ForwardPort
export type Memory = host.Memory
export type Stats = host.Stats
export type Session = host.Session
export type SessionEvent = host.SessionEvent
export type TerminalTemplate = host.TerminalTemplate
export type TerminalsStatus = host.TerminalsStatus
export type Screen = host.Screen
export type Output = host.Output
export type FileInfo = host.FileInfo
export type Listing = host.Listing
export type LocalAccount = host.LocalAccount
export type FileRoot = host.FileRoot
export type LspServer = host.LspServer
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
export type Account = users.Account
export type AccountState = users.AccountState
export type Directory = users.Directory
export type Invited = users.Invited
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

export type Profile = profiles.Profile
export type ProfileDraft = profiles.ProfileDraft
export type FeatureUse = profiles.FeatureUse
export type Catalogue = profiles.Catalogue

export type ServiceSpec = services.ServiceSpec
export type Service = services.Service
export type ServiceState = services.ServiceState
export type ServiceStatus = services.ServiceStatus
export type Revision = services.Revision
export type PortSpec = services.PortSpec
export type PortBind = services.PortBind
export type MountSpec = services.MountSpec
export type MountKind = services.MountKind
export type EnvVar = services.EnvVar
export type FileSpec = services.FileSpec
export type HealthSpec = services.HealthSpec
export type RestartPolicy = services.RestartPolicy
export type Container = services.Container
export type ContainerHealth = services.ContainerHealth
export type TerminalTarget = services.TerminalTarget
export type Volume = services.Volume
export type SecretInfo = secrets.SecretInfo

export type Detail = provisioners.Detail
export type ProvisionerState = provisioners.ProvisionerState
export type Health = provisioners.Health
export type ProvisionerInfo = provisioners.ProvisionerInfo
export type MachineState = machines.MachineState
export type Machine = machines.Machine
export type NewHost = machines.NewHost
export type Created = machines.Created
export type ExecResult = machines.ExecResult

/** An interface's name, as generated.ts has it. */
export type Iface = keyof Interfaces
/** A method of an interface, as Service.method. */
export type MethodOf<I extends Iface> = keyof Interfaces[I] & string
/** A method's input. */
export type In<I extends Iface, M extends MethodOf<I>> = Interfaces[I][M] extends { input: infer X } ? X : never
/** A method's output: a unary method's result, or one item of a stream. */
export type Out<I extends Iface, M extends MethodOf<I>> = Interfaces[I][M] extends { output: infer X } ? X : never

export const hostFacet = (id: string) => `host.${id.replace(/-/g, "")}`

/** Whether a file call names an account other than the agent, which the methods ending in As take. */
function asAccount(account?: string): account is string {
  return !!account && account !== "agent"
}

const none = undefined

/** Rookery's facets, typed by their interfaces. Each group checks nothing itself: errors come back as RpcError. */
export class Api {
  constructor(readonly rpc: Rpc) {}

  has(facet: string): boolean {
    return this.rpc.has(facet)
  }

  /** Makes a space current while one of its pages is open, for the calls to plugins; the result leaves it. */
  enterSpace(id: string): () => void {
    return this.rpc.enterSpace?.(id) ?? (() => {})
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
    invite: (r: {
      name: string
      type: HostType
      labels?: Record<string, string>
      expiresInMs?: number
      featureUses?: hosts.FeatureUse[]
    }) =>
      this.call("rookery.hosts", "Hosts.invite", {
        name: r.name,
        type: r.type,
        features: [],
        labels: r.labels ?? {},
        expiresInMs: r.expiresInMs,
        featureUses: r.featureUses?.length ? r.featureUses : undefined,
      }),
    /** The server's SSH key, for a host's authorized_keys. */
    sshKey: () => this.call("rookery.hosts", "Hosts.sshKey", null),
    /** A host's SSH host key, read by the server without logging in. */
    probe: (address: string, port?: number) => this.call("rookery.hosts", "Hosts.probe", { address, port }),
    /** Adds a host and enrols it over SSH from the server, as a job. */
    add: (r: HostAddRequest) => this.call("rookery.hosts", "Hosts.add", r),
    rollout: (r: { hosts?: string[]; types?: HostType[]; batch?: number; stopOnFailure?: boolean }) =>
      this.call("rookery.hosts", "Actions.rollout", {
        hosts: r.hosts ?? [],
        types: r.types ?? [],
        batch: r.batch ?? 1,
        stopOnFailure: r.stopOnFailure ?? false,
      }),
    update: (id: string, u: { name?: string; labels?: Record<string, string> }) =>
      this.call("rookery.hosts", "Hosts.update", { id, ...u }),
    remove: (id: string) => this.call("rookery.hosts", "Hosts.remove", { id, destroyMachine: false }),
    /** Every host the caller may view as it is, a synced event, then each change. */
    watch: (): Call => this.open("rookery.hosts", "rookery.hosts", "Hosts.watch", { ids: [] }),
    apply: (id: string, check = false) => this.call("rookery.hosts", "Actions.apply", { host: id, check, tags: [] }),
    /** Updates the rookeryd of these hosts to the server's build, as a job; none: every online host that is behind. */
    updateRookeryd: (ids: string[] = [], force = false) =>
      this.call("rookery.hosts", "Actions.updateRookeryd", { hosts: ids, force }),
  }

  readonly release = {
    current: () => this.call("rookery.release", "Release.current", null),
    setAutoUpdate: (on: boolean) => this.call("rookery.release", "Release.setAutoUpdate", on),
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
      /** The host's applied features: its facets host.<id>.f.<plugin>.<feature>. */
      features: () =>
        this.rpc
          .facets()
          .filter((n) => n.startsWith(`${f}.f.`))
          .sort()
          .map((n) => ({ facet: n, feature: n.slice(f.length + 3).replace(".", "/") })),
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
      /** Whether the host's rookeryd has the file methods that act as another account; an older one has not. */
      filesAs: () =>
        !!this.rpc.schema(f)?.services.some((s) => s.name === "Files" && s.methods.some((m) => m.name === "accounts")),
      /** The accounts the file methods may act as, with their roots; needs manage. */
      fileAccounts: () => c("Files.accounts", null),
      // The file methods act as the agent, or with an account other than the agent through the methods ending in As.
      list: (path: string, account?: string) =>
        asAccount(account) ? c("Files.listAs", { account, path, limit: 500 }) : c("Files.list", { path, limit: 500 }),
      read: async (path: string, length = 1 << 20, account?: string) => {
        const call = asAccount(account)
          ? this.open("rookery.host", f, "Files.readAs", { account, path, length })
          : this.open("rookery.host", f, "Files.read", { path, length })
        const out = (await call.result()) as host.FileData
        const data = await call.bytes(out.data)
        return { info: out.info, sha256: out.sha256, data }
      },
      /** What a path is, without its content; null when nothing is there. */
      stat: (path: string, account?: string) =>
        asAccount(account) ? c("Files.statAs", { account, path }) : c("Files.stat", path),
      /** Writes a file. With `ifMatch` (the SHA-256 it was read at) only while it still is that: else Aborted. */
      write_: async (path: string, data: Uint8Array, overwrite: boolean, account?: string, ifMatch?: Uint8Array) => {
        const call = asAccount(account)
          ? this.open("rookery.host", f, "Files.writeAs", { account, path, data: 1, overwrite, ifMatch })
          : this.open("rookery.host", f, "Files.write", { path, data: 1, overwrite, ifMatch })
        await call.sendBytes(1, data, true)
        return (await call.result()) as FileInfo
      },
      remove: (path: string, recursive: boolean, account?: string) =>
        asAccount(account) ? c("Files.removeAs", { account, path, recursive }) : c("Files.remove", { path, recursive }),
      /** The language servers the host offers, with whether each is installed. */
      lspServers: () => c("Lsp.servers", null),
      /** A language server in a workspace as a call: its stdout is byte token 0, what goes to its stdin token 1. */
      lspConnect: (server: string, workspace: string): Call =>
        this.open("rookery.host", f, "Lsp.connect", { server, workspace, data: 1 }),
      /** Joins a terminal: output on the token its result names, typing on INPUT, control frames on CONTROL. */
      join: (session: string, o: { readOnly?: boolean; size?: TermSize } = {}): Call =>
        this.open("rookery.host", f, "Sessions.attach", {
          session,
          readOnly: !!o.readOnly,
          input: 2,
          control: 3,
          size: o.size,
        }),
      /** The sessions, then each change: a snapshot first, and again after falling behind. */
      watch: (): Call => this.open("rookery.host", f, "Sessions.watch", null),
      terminals: {
        status: () => c("Terminals.status", null),
        templates: () => c("Terminals.templates", null),
        run: (o: { template?: string; command?: string[]; task?: string; title?: string; cwd?: string; size?: TermSize }) =>
          c("Terminals.run", {
            template: o.template || undefined,
            command: o.command ?? [],
            task: o.task || undefined,
            title: o.title || undefined,
            cwd: o.cwd || undefined,
            env: {},
            labels: {},
            keep: false,
            size: o.size,
          }),
        send: (session: string, text: string) => c("Terminals.send", { session, text, force: false, wait: false }),
        keys: (session: string, keys: string[]) => c("Terminals.keys", { session, keys }),
        interrupt: (session: string) => c("Terminals.interrupt", { session }),
        label: (session: string, labels: Record<string, string>) => c("Terminals.label", { session, labels }),
        keep: (session: string, keep: boolean) => c("Terminals.keep", { session, keep }),
        kill: (session: string) => c("Terminals.kill", session),
        put: async (session: string, name: string, data: Uint8Array) => {
          const call = this.open("rookery.host", f, "Terminals.put", { session, name, data: 1 })
          await call.sendBytes(1, data, true)
          return (await call.result()) as host.TerminalPlaced
        },
      },
      units: () => c("Units.list", null),
      unit: (name: string) => c("Units.get", name),
      unitAct: (unit: string, verb: UnitVerb) => c("Units.act", { unit, verb }),
      logs: (q: { unit?: string; priority?: number; limit?: number }) =>
        c("Logs.read", { unit: q.unit || none, priority: q.priority, limit: q.limit ?? 200 }),
      /** The ports on the host's loopback its features declare, which Network.connect reaches. */
      ports: () => c("Network.ports", null),
      /** A TCP connection to a declared port, as a call: its output is byte token 0, what it sends goes on token 1. */
      connect: (port: number): Call => this.open("rookery.host", f, "Network.connect", { port, data: 1 }),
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

  readonly blobs = {
    /** Keeps bytes as a blob the caller put. */
    put: async (name: string, contentType: string, data: Uint8Array): Promise<blobs.BlobInfo> => {
      const call = this.open("rookery.blobs", "rookery.blobs", "Blobs.put", { name, contentType, size: data.length, data: 1 })
      await call.sendBytes(1, data, true)
      return (await call.result()) as blobs.BlobInfo
    },
    get: (id: string) => this.call("rookery.blobs", "Blobs.get", id),
    read: async (id: string): Promise<Uint8Array> => {
      // The data comes on token 1. It is read alongside the result, which waits for the call's end: a blob larger
      // than the credit window would otherwise hold the call open.
      const call = this.open("rookery.blobs", "rookery.blobs", "Blobs.read", { id })
      const [data] = await Promise.all([call.bytes(1), call.result()])
      return data
    },
  }

  readonly users = {
    me: () => this.call("rookery.users", "Users.me", null),
    updateMe: (r: { handle?: string; pronouns?: string; avatar?: string; removeAvatar?: boolean }) =>
      this.call("rookery.users", "Users.updateMe", r),
    search: (text: string, limit = 10) => this.call("rookery.users", "Users.search", { text, limit }),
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
    /** Whether the identity provider's accounts are managed here. */
    directory: () => this.call("rookery.users", "Directory.directory", null),
    /** Every account at the identity provider, page by page. */
    accounts: async () => {
      const out: users.Account[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.call("rookery.users", "Directory.accounts", { limit: 500, after })
        out.push(...page.accounts)
        if (!page.next) return out
        after = page.next
      }
    },
    invite: (email: string, name: string, groups: string[], mail: boolean) =>
      this.call("rookery.users", "Directory.invite", { email, name, groups, mail }),
    setActive: (subject: string, active: boolean) => this.call("rookery.users", "Directory.setActive", { subject, active }),
    remove: (subject: string) => this.call("rookery.users", "Directory.remove", subject),
    resetPassword: (subject: string, mail: boolean) => this.call("rookery.users", "Directory.resetPassword", { subject, mail }),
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
    trust: (source: string, keys: string[]) => this.call("rookery.plugins", "Sources.trust", { source, keys }),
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
    list: () => this.call("rookery.provisioners", "Provisioners.list", null),
    check: (facet: string) => this.call("rookery.provisioners", "Provisioners.check", facet),
    /** A provisioner facet's schema, as the hub gave it to this session. */
    schema: (facet: string) => this.rpc.schema(facet),
  }

  readonly machines = {
    list: async (q: { provisioner?: string; host?: string } = {}) => {
      const out: Machine[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.call("rookery.machines", "Machines.list", {
          provisioner: q.provisioner || none,
          host: q.host || none,
          limit: 200,
          after,
        })
        out.push(...page.machines)
        if (!page.next || page.machines.length === 0) return out
        after = page.next
      }
    },
    get: (id: string) => this.call("rookery.machines", "Machines.get", id),
    create: (r: { name: string; provisioner: string; arguments: Record<string, unknown>; host?: NewHost }) =>
      this.call("rookery.machines", "Machines.create", {
        name: r.name,
        provisioner: r.provisioner,
        arguments: toValueMap(r.arguments),
        host: r.host,
      }),
    destroy: (id: string) => this.call("rookery.machines", "Machines.destroy", id),
    setPower: (id: string, state: "running" | "stopped") => this.call("rookery.machines", "Machines.setPower", { id, state }),
    refresh: (id: string) => this.call("rookery.machines", "Machines.refresh", id),
    exec: (id: string, command: string[]) => this.call("rookery.machines", "Machines.exec", { id, command }),
  }

  readonly services = {
    list: async (q: { host?: string; text?: string } = {}) => {
      const out: Service[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.call("rookery.services", "Services.list", {
          host: q.host || none,
          text: q.text || none,
          limit: 200,
          after,
        })
        out.push(...page.services)
        if (!page.next || page.services.length === 0) return out
        after = page.next
      }
    },
    get: (id: string) => this.call("rookery.services", "Services.get", id),
    create: (name: string, host: string, spec: ServiceSpec) =>
      this.call("rookery.services", "Services.create", { name, host, spec }),
    rename: (id: string, name: string) => this.call("rookery.services", "Services.update", { id, name }),
    put: (id: string, base: number, spec: ServiceSpec, note?: string) =>
      this.call("rookery.services", "Services.put", { id, base, spec, note: note || none }),
    revision: (id: string, revision: number) => this.call("rookery.services", "Services.revision", { id, revision }),
    revisions: (id: string, limit = 100) => this.call("rookery.services", "Services.revisions", { id, limit }),
    remove: (id: string, keepVolumes?: boolean) => this.call("rookery.services", "Services.remove", { id, keepVolumes }),
    deploy: (id: string, revision?: number, pull = false) =>
      this.call("rookery.services", "Deploys.deploy", { id, revision, pull }),
    rollback: (id: string, revision?: number) => this.call("rookery.services", "Deploys.rollback", { id, revision }),
    start: (id: string) => this.call("rookery.services", "Deploys.start", id),
    stop: (id: string) => this.call("rookery.services", "Deploys.stop", id),
    restart: (id: string) => this.call("rookery.services", "Deploys.restart", id),
    status: (id: string) => this.call("rookery.services", "Deploys.status", id),
    /** A service's container logs as a stream of LogItem: the tail, then new lines with follow. */
    logs: (id: string, tail: number, follow: boolean): Call =>
      this.open("rookery.services", "rookery.services", "Deploys.logs", { id, tail, follow }),
    terminal: (id: string, container?: string) =>
      this.call("rookery.services", "Deploys.terminal", { id, container: container || none }),
  }

  readonly volumes = {
    list: (host: string, sizes = false) => this.call("rookery.services", "Volumes.list", { host, all: false, sizes }),
    get: (host: string, name: string) => this.call("rookery.services", "Volumes.get", { host, name }),
    create: (host: string, name: string, owner?: string, keep?: boolean) =>
      this.call("rookery.services", "Volumes.create", { host, name, owner: owner || none, labels: {}, keep }),
    setKeep: (host: string, name: string, keep: boolean) => this.call("rookery.services", "Volumes.update", { host, name, keep }),
    remove: (host: string, name: string) => this.call("rookery.services", "Volumes.remove", { host, name }),
    prune: (host: string, dryRun: boolean) => this.call("rookery.services", "Volumes.prune", { host, dryRun }),
  }

  /** The global secrets of a namespace, by name, without their values. */
  readonly secrets = {
    list: (namespace: string) => this.call("rookery.secrets", "Secrets.list", { namespace, scope: "global" }),
    set: (namespace: string, name: string, value: string) =>
      this.call("rookery.secrets", "Secrets.set", {
        key: { namespace, name, scope: "global" },
        value: new TextEncoder().encode(value),
      }),
  }

  /** Settings, read at a place (a space, a machine) and written at one of its layers; global without one. */
  readonly settings = {
    get: (namespace: string, key: string, at: SettingPlace = {}) =>
      this.call("rookery.settings", "Settings.get", { namespace, key, space: at.space, host: at.host }),
    list: (namespace: string, at: SettingPlace = {}) =>
      this.call("rookery.settings", "Settings.list", { namespace, space: at.space, host: at.host }),
    namespaces: () => this.call("rookery.settings", "Settings.namespaces", null),
    set: (namespace: string, key: string, value: Value, layer: SettingLayerRef = { scope: "global" }, locked?: boolean) =>
      this.call("rookery.settings", "Settings.set", {
        namespace,
        key,
        scope: layer.scope,
        space: layer.space,
        host: layer.host,
        value,
        locked,
      }),
    reset: (namespace: string, key: string, layer: SettingLayerRef = { scope: "global" }) =>
      this.call("rookery.settings", "Settings.reset", {
        namespace,
        key,
        scope: layer.scope,
        space: layer.space,
        host: layer.host,
      }),
  }

  readonly spaces = {
    list: () => this.call("rookery.spaces", "Spaces.list", null),
    get: (id: string) => this.call("rookery.spaces", "Spaces.get", { variant: "id", value: id }),
    kinds: () => this.call("rookery.spaces", "Spaces.kinds", null),
    create: (r: { name: string; kind: string; parent?: string; description?: string; slug?: string; key?: string }) =>
      this.call("rookery.spaces", "Spaces.create", r),
    update: (r: spaces.UpdateSpace) => this.call("rookery.spaces", "Spaces.update", r),
  }
}
