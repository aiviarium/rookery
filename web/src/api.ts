// Typed calls on Rookery's facets, as their interfaces in interfaces/ define them. Values are the codec's JS
// representation: uuids are strings, timestamps Dates, enums their value names, unions { variant, value }.

import type { Facet, TypeRef } from "@aiviarium/sparrow"
import type { Call, Rpc } from "./rpc"
import { toValue, toValueMap, type Value } from "./value"

export type Level = "view" | "use" | "manage"
export type Tone = "neutral" | "info" | "ok" | "warn" | "danger"

export interface Precondition {
  reason: string
  message: string
  fix?: string
}
export interface Failure {
  status: number
  message: string
}
export interface JobRef {
  id: string
  kind: string
  subject?: string
}

// ---- rookery.console

export type ConsoleHostState = "online" | "degraded" | "offline" | "pending"
export interface HostSummary {
  id: string
  name: string
  state: ConsoleHostState
  lastSeenAt?: Date
}
export interface Overview {
  hosts: HostSummary[]
  hostCounts: Record<string, number>
  running: JobRef[]
  failed: JobRef[]
  unread: number
}
export interface HostPage {
  host: HostSummary
  machine?: string
  jobs: JobRef[]
  level: Level
}

// ---- rookery.hosts

export type HostType = "managed" | "node" | "workstation"
export type HostState = "pending" | "online" | "offline"
export interface HostInfo {
  id: string
  name: string
  facet: string
  type: HostType
  state: HostState
  labels: Record<string, string>
  address?: string
  version?: string
  behind: boolean
  sessions: number
  lastSeenAt?: Date
  createdAt: Date
  level: Level
  problem?: Precondition
}
export interface Invite {
  id: string
  kind: "person" | "host"
  token: string
  expiresAt: Date
  uses: number
}
export interface HostInvited {
  host: HostInfo
  invite: Invite
}
export type HostEvent =
  | { variant: "changed"; value: HostInfo }
  | { variant: "removed"; value: string }
  | { variant: "synced"; value?: null }

export interface Argument {
  name: string
  label: string
  description?: string
  kind: "text" | "longText" | "secret" | "number" | "boolean" | "choice" | "size" | "path" | "list"
  required: boolean
  default?: Value
  choices?: Value[]
}
export interface ActionInfo {
  name: string
  label: string
  description?: string
  arguments: Argument[]
  level: Level
  changes: boolean
  confirm?: string
  unavailable?: Precondition
}

// ---- host.<id> (rookery.host@1)

export interface TermSize {
  cols: number
  rows: number
}
export interface HostStatus {
  id: string
  hostname: string
  version: string
  os: { name: string; version: string; arch: string; kernel: string }
  bootedAt: Date
  type: HostType
  features: string[]
  roots: { path: string; writable: boolean }[]
  sessions: number
}
export interface Memory {
  total: number
  used: number
  available: number
}
export interface Stats {
  at: Date
  load: number[]
  cpus: number
  cpu: number
  memory: Memory
  swap: Memory
  filesystems: { mount: string; fstype: string; total: number; used: number; available: number }[]
  units: { active: number; failed: number; inactive: number }
  uptimeMs: number
}
export interface Session {
  id: string
  kind: "terminal" | "process"
  title?: string
  command: string[]
  account: string
  owner: string
  action?: string
  state: "running" | "exited"
  exitCode?: number
  startedAt: Date
  endedAt?: Date
  size?: TermSize
  outputBytes: number
}
export interface Screen {
  lines: string[]
  cursorRow: number
  cursorCol: number
  size: TermSize
  offset: number
}
export interface Output {
  data: Uint8Array
  from: number
  next: number
  ended: boolean
}
export interface FileInfo {
  path: string
  kind: "file" | "directory" | "symlink" | "other"
  size: number
  mode: number
  modifiedAt: Date
  target?: string
}
export interface Listing {
  path: string
  entries: FileInfo[]
  next?: Uint8Array
}
export interface SystemUnit {
  name: string
  description: string
  load: string
  active: string
  sub: string
  enabled?: string
}
export type UnitVerb = "start" | "stop" | "restart" | "reload" | "enable" | "disable"
export interface JournalEntry {
  cursor: Uint8Array
  at: Date
  unit?: string
  priority: number
  message: string
  pid?: number
}

// ---- rookery.mesh

export interface InviteInfo {
  id: string
  kind: "person" | "host"
  label: string
  host?: string
  createdAt: Date
  createdBy: string
  expiresAt: Date
  uses: number
}
export interface CaInfo {
  fingerprint: Uint8Array
  name: string
  role: "online" | "offline"
  notBefore: Date
  notAfter: Date
  groups: string[]
  networks: string[]
  signing: boolean
}
export interface CaStatus {
  network: string
  cas: CaInfo[]
  issued: number
  revoked: number
}
export interface CertificateInfo {
  fingerprint: Uint8Array
  host?: string
  principal?: string
  address: string
  groups: string[]
  notBefore: Date
  notAfter: Date
  revoked: boolean
}
export type RevokeTarget =
  | { variant: "certificate"; value: Uint8Array }
  | { variant: "host"; value: string }
  | { variant: "principal"; value: string }

// ---- rookery.users and rookery.access

export interface User {
  id: string
  principal: string
  name: string
  email?: string
  disabled: boolean
  groups: string[]
  createdAt: Date
  lastSeenAt?: Date
}
export interface Me {
  user: User
  admin: boolean
}
export interface Group {
  id: string
  principal: string
  name: string
  description?: string
  builtin: boolean
  members: number
}
export interface Grant {
  principal: string
  resource: string
  level: Level
  createdAt: Date
  createdBy: string
}
export interface GrantList {
  resource: string
  owner?: string
  grants: Grant[]
  inherited: Grant[]
}

// ---- rookery.jobs and rookery.audit

export type JobState = "queued" | "running" | "succeeded" | "failed" | "cancelled"
export interface Job {
  id: string
  kind: string
  subject?: string
  state: JobState
  params: Record<string, Value>
  result?: Value
  failure?: Failure
  progress?: { done: number; total?: number; note?: string }
  attempt: number
  maxAttempts: number
  cancelRequested: boolean
  createdAt: Date
  createdBy: string
  startedAt?: Date
  finishedAt?: Date
  parent?: string
}
export interface LogItem {
  seq: number
  at: Date
  level: "debug" | "info" | "warn" | "error"
  text: string
}
export type JobEvent =
  | { variant: "state"; value: Job }
  | { variant: "log"; value: LogItem }
  | { variant: "progress"; value: { done: number; total?: number; note?: string } }
export interface AuditEntry {
  seq: number
  at: Date
  actor: string
  via?: string
  action: string
  subject?: string
  details: Record<string, Value>
  outcome?: Failure
}
export interface AuditQuery {
  actor?: string
  actions?: string[]
  subject?: string
  failedOnly?: boolean
  limit?: number
}

// ---- rookery.plugins and rookery.settings

export interface PluginSource {
  id: string
  kind: "builtin" | "folder" | "git"
  location: string
  ref?: string
  commit: string
  latest?: string
  checkedAt?: Date
  plugins: string[]
  problem?: Failure
}
/** What a plugin contributes, as its plugin.ts evaluated in the sandbox (rookery.plugins PluginDefinition). */
export interface PluginDefinition {
  features: {
    id: string
    label: string
    description?: string
    hostTypes: string[]
    requires: string[]
    packages: string[]
    offers: { type: string; label: string; description?: string }[]
  }[]
  collections: { name: string; row: string; scope: string }[]
  webhooks: { name: string; job: string }[]
  migrates: boolean
}
export interface PluginInfo {
  id: string
  label: string
  description?: string
  version: string
  source: string
  commit: string
  state: "active" | "disabled" | "failed" | "installing"
  problem?: Failure
  permissions: string[]
  definition: PluginDefinition
  facets: string[]
  installedAt: Date
  updatedAt: Date
}
/** What installing a plugin would accept: its manifest and its definition, with the digest to accept them by. */
export interface PluginReview {
  plugin: string
  label: string
  description?: string
  version: string
  license?: string
  permissions: string[]
  requires: Record<string, string>
  definition: PluginDefinition
  digest: Uint8Array
  installed?: string
  refused?: string
}
export interface AcceptedPlugin {
  plugin: string
  digest: Uint8Array
}
export interface Webhook {
  plugin: string
  name: string
  path: string
  ready: boolean
  hasSecret: boolean
  deliveries: { at: Date; status: number }[]
}
export interface Setting {
  namespace: string
  key: string
  value?: Value
  from?: "default" | "global" | "space" | "user"
  declaration: Argument
}

/** The host facet of a host, by its id: host. and the 32 hex digits. */
// ---- rookery.provisioners and rookery.machines

export interface Detail {
  label: string
  value: string
}
export type ProvisionerState = "ready" | "degraded" | "unreachable"
export interface Health {
  state: ProvisionerState
  message?: string
  details: Detail[]
}
/** A provisioner facet at the hub, host.<id>.prov.<plugin>.<type>. */
export interface ProvisionerInfo {
  facet: string
  type: string
  node?: string
  label: string
  description?: string
  machines: number
  level: Level
}
export type MachineState = "pending" | "running" | "stopped" | "failed" | "gone" | "unknown"
export interface Endpoint {
  name: string
  address: string
  port: number
  protocol: "tcp" | "udp"
  hint?: string
}
export interface Machine {
  id: string
  name: string
  /** The provisioner facet that holds it. */
  provisioner: string
  host?: string
  externalId?: string
  state: MachineState
  address?: string
  endpoints: Endpoint[]
  arguments: Record<string, Value>
  createdAt: Date
  checkedAt?: Date
  problem?: Failure
  level: Level
}
export interface NewHost {
  name: string
  type: HostType
  features: string[]
  labels: Record<string, string>
}
export interface Created {
  machine: string
  host?: string
  job: JobRef
}
export interface ExecResult {
  exit: number | bigint
  stdout: Uint8Array
  stderr: Uint8Array
}

/** The method a provisioner adds for making machines; its input's arguments field is the kind's own struct. */
export const CREATE_METHOD = "createMachine"

/** A provisioner facet's create arguments, as form arguments from their rookery.ui annotations; undefined when it makes no machines. */
export function createArguments(f: Facet | undefined): Argument[] | undefined {
  if (!f) return undefined
  const m = f.services.flatMap((s) => s.methods).find((x) => x.name === CREATE_METHOD)
  if (!m || typeof m.input !== "number") return undefined
  const types = new Map(f.types.map((t) => [t.id, t]))
  const input = types.get(m.input)
  if (!input || input.kind !== "struct") return undefined
  const field = input.fields.find((x) => x.name === "arguments")
  const st = field && typeof field.type === "number" ? types.get(field.type) : undefined
  if (!st || st.kind !== "struct") return undefined
  return st.fields.map((x) => {
    const a = x.annotations ?? {}
    const text = (k: string) => (typeof a[`rookery.ui.${k}`] === "string" ? (a[`rookery.ui.${k}`] as string) : undefined)
    const def = a["rookery.ui.default"]
    return {
      name: x.name,
      label: text("label") ?? x.name,
      description: text("help"),
      kind: argumentKind(x.type),
      required: (x.flags & 1) === 0,
      default: def === undefined || def === null ? undefined : toValue(def),
    }
  })
}

function argumentKind(t: TypeRef): Argument["kind"] {
  let r: TypeRef = t
  while (Array.isArray(r) && r[0] === 2) r = r[1]
  if (r === 1) return "boolean"
  if (r === 2 || r === 3 || r === 4 || r === 5) return "number"
  if (Array.isArray(r) && r[0] === 0) return "list"
  return "text"
}

export const hostFacet = (id: string) => `host.${id.replace(/-/g, "")}`
/** A host's resource for grants. */
export const hostResource = (id: string) => `host://${id.replace(/-/g, "")}`

const none = undefined

/** Rookery's facets, typed. Each group checks nothing itself: errors come back as RpcError. */
export class Api {
  constructor(readonly rpc: Rpc) {}

  has(facet: string): boolean {
    return this.rpc.has(facet)
  }

  private c<T>(facet: string, method: string, input?: unknown): Promise<T> {
    return this.rpc.call(facet, method, input) as Promise<T>
  }

  readonly console = {
    overview: () => this.c<Overview>("rookery.console", "Console.overview", null),
    hostPage: (id: string) => this.c<HostPage>("rookery.console", "Console.hostPage", id),
  }

  readonly hosts = {
    list: async (q: { text?: string; limit?: number } = {}) => {
      const out: HostInfo[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.c<{ hosts: HostInfo[]; next?: Uint8Array }>("rookery.hosts", "Hosts.list", {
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
    get: (id: string) => this.c<HostInfo>("rookery.hosts", "Hosts.get", id),
    invite: (r: { name: string; type: HostType; labels?: Record<string, string>; expiresInMs?: number }) =>
      this.c<HostInvited>("rookery.hosts", "Hosts.invite", {
        name: r.name,
        type: r.type,
        features: [],
        labels: r.labels ?? {},
        expiresInMs: r.expiresInMs,
      }),
    update: (id: string, u: { name?: string; labels?: Record<string, string> }) =>
      this.c<HostInfo>("rookery.hosts", "Hosts.update", { id, ...u }),
    remove: (id: string) => this.c<JobRef>("rookery.hosts", "Hosts.remove", { id, destroyMachine: false }),
    watch: (): Call => this.rpc.open("rookery.hosts", "Hosts.watch", { ids: [] }),
    apply: (id: string, check = false) => this.c<JobRef>("rookery.hosts", "Actions.apply", { host: id, check, tags: [] }),
  }

  /** One host's own facet. */
  host(id: string) {
    const f = hostFacet(id)
    return {
      facet: f,
      reachable: () => this.rpc.has(f),
      /** The host's applied features: its facets host.<id>.f.<plugin>.<feature>, each with its methods. */
      features: () =>
        this.rpc
          .facets()
          .filter((n) => n.startsWith(`${f}.f.`))
          .sort()
          .map((n) => ({ facet: n, feature: n.slice(f.length + 3).replace(".", "/"), methods: this.rpc.methods(n) })),
      status: () => this.c<HostStatus>(f, "Host.status", null),
      stats: () => this.c<Stats>(f, "Host.stats", null),
      update: () => this.c<Session>(f, "Host.update", null),
      power: (verb: "reboot" | "poweroff" | "suspend", force: boolean) => this.c<null>(f, "Host.power", { verb, force }),
      sessions: (all: boolean) => this.c<Session[]>(f, all ? "Sessions.listAll" : "Sessions.list", null),
      open: (o: { kind: "terminal" | "process"; command?: string[]; size?: TermSize; title?: string }) =>
        this.c<Session>(f, "Sessions.open", { kind: o.kind, command: o.command ?? [], env: {}, size: o.size, title: o.title }),
      openAs: (o: { account: string; size?: TermSize; title?: string }) =>
        this.c<Session>(f, "Sessions.openPrivileged", {
          session: { kind: "terminal", command: [], env: {}, size: o.size, title: o.title },
          account: o.account,
        }),
      screen: (session: string) => this.c<Screen>(f, "Sessions.screen", { session, ansi: false }),
      output: (session: string, from?: number) => this.c<Output>(f, "Sessions.output", { session, from }),
      write: (session: string, data: Uint8Array) => this.c<null>(f, "Sessions.write", { session, data }),
      resize: (session: string, size: TermSize) => this.c<null>(f, "Sessions.resize", { session, size }),
      close: (session: string) => this.c<null>(f, "Sessions.close", session),
      list: (path: string) => this.c<Listing>(f, "Files.list", { path, limit: 500 }),
      read: async (path: string, length = 1 << 20) => {
        const call = this.rpc.open(f, "Files.read", { path, length })
        const out = (await call.result()) as { info: FileInfo; data: number }
        const data = await call.bytes(out.data)
        return { info: out.info, data }
      },
      write_: async (path: string, data: Uint8Array, overwrite: boolean) => {
        const call = this.rpc.open(f, "Files.write", { path, data: 1, overwrite })
        await call.sendBytes(1, data, true)
        return (await call.result()) as FileInfo
      },
      remove: (path: string, recursive: boolean) => this.c<null>(f, "Files.remove", { path, recursive }),
      units: () => this.c<SystemUnit[]>(f, "Units.list", null),
      unit: (name: string) => this.c<{ unit: SystemUnit; properties: Record<string, string> }>(f, "Units.get", name),
      unitAct: (unit: string, verb: UnitVerb) => this.c<null>(f, "Units.act", { unit, verb }),
      logs: (q: { unit?: string; priority?: number; limit?: number }) =>
        this.c<{ entries: JournalEntry[] }>(f, "Logs.read", {
          unit: q.unit || none,
          priority: q.priority,
          limit: q.limit ?? 200,
        }),
    }
  }

  readonly mesh = {
    status: () => this.c<CaStatus>("rookery.mesh", "Ca.status", null),
    certificates: (q: { expired?: boolean } = {}) =>
      this.c<{ certificates: CertificateInfo[] }>("rookery.mesh", "Ca.certificates", { expired: !!q.expired, limit: 200 }),
    revoke: (target: RevokeTarget, reason?: string) =>
      this.c<unknown[]>("rookery.mesh", "Ca.revoke", { target, reason: reason || none }),
    invites: () => this.c<InviteInfo[]>("rookery.mesh", "Invites.list", null),
    invite: (r: { name?: string; expiresInMs?: number; uses?: number }) => this.c<Invite>("rookery.mesh", "Invites.invite", r),
    revokeInvite: (id: string) => this.c<null>("rookery.mesh", "Invites.revoke", id),
  }

  readonly users = {
    me: () => this.c<Me>("rookery.users", "Users.me", null),
    list: async (includeDisabled = true) =>
      (await this.c<{ users: User[] }>("rookery.users", "Users.list", { includeDisabled, limit: 500 })).users,
    setDisabled: (id: string, disabled: boolean) => this.c<User>("rookery.users", "Users.setDisabled", { id, disabled }),
    groups: () => this.c<Group[]>("rookery.users", "Groups.groups", null),
    createGroup: (name: string, description?: string) =>
      this.c<Group>("rookery.users", "Groups.createGroup", { name, description: description || none }),
    deleteGroup: (id: string) => this.c<null>("rookery.users", "Groups.deleteGroup", id),
    members: (id: string) => this.c<User[]>("rookery.users", "Groups.members", id),
    addMember: (group: string, user: string) => this.c<null>("rookery.users", "Groups.addMember", { group, user }),
    removeMember: (group: string, user: string) => this.c<null>("rookery.users", "Groups.removeMember", { group, user }),
  }

  readonly access = {
    grants: (resource: string) => this.c<GrantList>("rookery.access", "Access.grants", resource),
    grant: (resource: string, principal: string, level: Level) =>
      this.c<Grant>("rookery.access", "Access.grant", { resource, principal, level }),
    revoke: (resource: string, principal: string) => this.c<null>("rookery.access", "Access.revoke", { resource, principal }),
  }

  readonly jobs = {
    list: async (q: { states?: JobState[]; subject?: string; kinds?: string[]; limit?: number } = {}) =>
      (
        await this.c<{ jobs: Job[] }>("rookery.jobs", "Jobs.list", {
          kinds: q.kinds ?? [],
          subject: q.subject || none,
          states: q.states ?? [],
          limit: q.limit ?? 100,
        })
      ).jobs,
    get: (id: string) => this.c<Job>("rookery.jobs", "Jobs.get", id),
    log: async (id: string, after?: number) =>
      (await this.c<{ items: LogItem[]; state: JobState }>("rookery.jobs", "Jobs.log", { id, after, limit: 1000 })).items,
    watch: (id: string): Call => this.rpc.open("rookery.jobs", "Jobs.watch", { id, log: true }),
    cancel: (id: string) => this.c<Job>("rookery.jobs", "Jobs.cancel", id),
    retry: (id: string) => this.c<JobRef>("rookery.jobs", "Jobs.retry", id),
  }

  readonly audit = {
    list: async (q: AuditQuery = {}) =>
      (
        await this.c<{ entries: AuditEntry[] }>("rookery.audit", "Audit.list", {
          actor: q.actor || none,
          actions: q.actions ?? [],
          subject: q.subject || none,
          failedOnly: !!q.failedOnly,
          limit: q.limit ?? 200,
        })
      ).entries,
  }

  readonly plugins = {
    sources: () => this.c<PluginSource[]>("rookery.plugins", "Sources.list", null),
    addSource: (kind: "folder" | "git", location: string, ref?: string) =>
      this.c<{ source: string; job: JobRef }>("rookery.plugins", "Sources.add", { kind, location, ref: ref || none }),
    removeSource: (id: string) => this.c<null>("rookery.plugins", "Sources.remove", id),
    check: (source?: string) => this.c<JobRef>("rookery.plugins", "Sources.check", { source }),
    accept: (source: string, commit: string, plugins: AcceptedPlugin[]) =>
      this.c<JobRef>("rookery.plugins", "Sources.accept", { source, commit, plugins }),
    list: () => this.c<PluginInfo[]>("rookery.plugins", "Plugins.list", null),
    review: (source: string, plugins: string[], commit?: string) =>
      this.c<PluginReview[]>("rookery.plugins", "Plugins.review", { source, plugins, commit: commit || none }),
    install: (source: string, plugins: AcceptedPlugin[]) =>
      this.c<JobRef>("rookery.plugins", "Plugins.install", { source, plugins }),
    uninstall: (id: string) => this.c<JobRef>("rookery.plugins", "Plugins.uninstall", id),
    setEnabled: (plugin: string, enabled: boolean) =>
      this.c<PluginInfo>("rookery.plugins", "Plugins.setEnabled", { plugin, enabled }),
    webhooks: () => this.c<Webhook[]>("rookery.plugins", "Webhooks.list", null),
    setWebhookSecret: (plugin: string, name: string, secret: Uint8Array) =>
      this.c<null>("rookery.plugins", "Webhooks.setSecret", { plugin, name, secret }),
  }

  readonly provisioners = {
    list: () => this.c<ProvisionerInfo[]>("rookery.provisioners", "Provisioners.list", null),
    check: (facet: string) => this.c<Health>("rookery.provisioners", "Provisioners.check", facet),
    /** A provisioner facet's schema, as the hub gave it to this session. */
    schema: (facet: string) => this.rpc.schema(facet),
  }

  readonly machines = {
    list: async (q: { provisioner?: string; host?: string } = {}) => {
      const out: Machine[] = []
      let after: Uint8Array | undefined
      for (;;) {
        const page = await this.c<{ machines: Machine[]; next?: Uint8Array }>("rookery.machines", "Machines.list", {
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
    get: (id: string) => this.c<Machine>("rookery.machines", "Machines.get", id),
    create: (r: { name: string; provisioner: string; arguments: Record<string, unknown>; host?: NewHost }) =>
      this.c<Created>("rookery.machines", "Machines.create", {
        name: r.name,
        provisioner: r.provisioner,
        arguments: toValueMap(r.arguments),
        host: r.host,
      }),
    destroy: (id: string) => this.c<JobRef>("rookery.machines", "Machines.destroy", id),
    setPower: (id: string, state: "running" | "stopped") =>
      this.c<JobRef>("rookery.machines", "Machines.setPower", { id, state }),
    refresh: (id: string) => this.c<Machine>("rookery.machines", "Machines.refresh", id),
    exec: (id: string, command: string[]) => this.c<ExecResult>("rookery.machines", "Machines.exec", { id, command }),
  }

  readonly settings = {
    list: (namespace: string) => this.c<Setting[]>("rookery.settings", "Settings.list", { namespace }),
    set: (namespace: string, key: string, value: Value) =>
      this.c<null>("rookery.settings", "Settings.set", { namespace, key, scope: "global", value }),
    reset: (namespace: string, key: string) =>
      this.c<null>("rookery.settings", "Settings.reset", { namespace, key, scope: "global" }),
  }
}
