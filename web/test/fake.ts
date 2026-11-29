// A fake of Rookery's facets for the console's tests: a small world (a host, people, groups, grants, the mesh,
// jobs, plugins) that the handlers read and change, and a record of every call.

import type {
  AuditEntry,
  Catalogue,
  CertificateInfo,
  Grant,
  Group,
  HostEvent,
  HostInfo,
  Iface,
  In,
  InviteInfo,
  Job,
  MethodOf,
  Out,
  PluginInfo,
  PluginSource,
  Problem,
  Profile,
  ProvisionerInfo,
  ProvisionerType,
  Resource,
  Screen,
  Session,
  Setting,
  User,
  Webhook,
} from "../src/api"
import type { Call, CallOptions, Rpc } from "../src/rpc"
import { Code, RpcError } from "../src/rpc"
import { type Facet, facetBytes, incusServer, incusTypes } from "./facets"

export const HOST_ID = "0f7c2a9e-1b3d-4c5e-8f60-123456789abc"
export const HOST_HEX = HOST_ID.replace(/-/g, "")
const t0 = new Date("2026-11-01T10:00:00Z")

type Handler = (input: any) => unknown | Promise<unknown>
type Typed<I extends Iface, M extends MethodOf<I>> = (input: In<I, M>) => Out<I, M> | Promise<Out<I, M>>

export interface World {
  hosts: HostInfo[]
  users: User[]
  groups: Group[]
  members: Record<string, string[]>
  grants: Grant[]
  invites: InviteInfo[]
  certs: CertificateInfo[]
  jobs: Job[]
  audit: AuditEntry[]
  sources: PluginSource[]
  plugins: PluginInfo[]
  webhooks: Webhook[]
  settings: Setting[]
  sessions: Session[]
  provisioners: ProvisionerInfo[]
  provisionerTypes: ProvisionerType[]
  resources: Resource[]
  screen: Screen
  typed: Uint8Array[]
  profiles: Profile[]
  catalogue: Catalogue
  /** What each process session wrote. */
  output: Record<string, string>
  /** Live facets beside the platform's, such as a feature's, by name. */
  liveFacets: Facet[]
}

export function world(): World {
  return {
    hosts: [
      {
        id: HOST_ID,
        name: "web-1",
        facet: `host.${HOST_HEX}`,
        type: "managed",
        state: "online",
        labels: { env: "test" },
        behind: false,
        sessions: 0,
        lastSeenAt: t0,
        createdAt: t0,
        level: "manage",
        profileRevision: 1,
      },
    ],
    users: [
      { id: "u-ada", principal: "user:ada", name: "Ada", disabled: false, groups: ["g-admin"], createdAt: t0, lastSeenAt: t0 },
      { id: "u-mo", principal: "user:mo", name: "Mo", disabled: false, groups: [], createdAt: t0 },
    ],
    groups: [
      { id: "g-admin", principal: "group:admin", name: "admin", builtin: true, members: 1 },
      { id: "g-ops", principal: "group:ops", name: "ops", builtin: false, members: 0 },
    ],
    members: { "g-admin": ["u-ada"], "g-ops": [] },
    grants: [],
    invites: [],
    certs: [
      {
        fingerprint: new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]),
        host: HOST_ID,
        address: "10.42.0.2",
        groups: ["host"],
        notBefore: t0,
        notAfter: new Date("2027-11-01T10:00:00Z"),
        revoked: false,
      },
    ],
    jobs: [
      {
        id: "j-1",
        kind: "host.apply",
        subject: `host://${HOST_HEX}`,
        state: "failed",
        params: {},
        failure: { status: 9, message: "the disk is full" },
        attempt: 1,
        maxAttempts: 3,
        cancelRequested: false,
        createdAt: t0,
        createdBy: "user:ada",
        logSize: 0,
      },
    ],
    audit: [{ seq: 1, at: t0, actor: "user:ada", action: "rookery.hosts.invite", subject: `host://${HOST_HEX}`, details: {} }],
    sources: [
      { id: "s-1", kind: "builtin", location: "builtin", commit: "", plugins: ["incus", "docker"] },
      {
        id: "s-2",
        kind: "git",
        location: "https://git.example/plugins.git",
        commit: "aaaaaaaaaaaaaaaa",
        latest: "bbbbbbbbbbbbbbbb",
        plugins: ["caddy"],
      },
    ],
    plugins: [
      {
        id: "incus",
        label: "Incus",
        version: "1.0.0",
        source: "s-1",
        commit: "",
        state: "active",
        permissions: ["machines:apply"],
        definition: {
          features: [
            {
              id: "server",
              label: "Incus server",
              hostTypes: ["node"],
              requires: [],
              packages: ["incus"],
              units: ["incus.service"],
              offers: [{ type: "vm", label: "Incus VM" }],
              facet: facetBytes(incusServer),
            },
          ],
          collections: [],
          webhooks: [{ name: "events", job: "incus.events", verify: { scheme: "hmac" } }],
          migrates: false,
          types: facetBytes(incusTypes),
          settings: "Settings",
          connections: [],
          schedules: [{ name: "prune", job: "incus.prune", cron: "0 3 * * *", params: {} }],
          spaceKinds: [],
          migratesData: false,
        },
        facets: ["incus"],
        installedAt: t0,
        updatedAt: t0,
      },
    ],
    webhooks: [{ plugin: "incus", name: "events", path: "/hooks/incus/events", ready: false, hasSecret: false, deliveries: [] }],
    settings: [
      {
        namespace: "incus",
        key: "pool",
        value: { variant: "text", value: "default" },
        from: "global",
        declaration: { name: "pool", label: "Storage pool", kind: "text", required: false },
      },
    ],
    sessions: [],
    provisioners: [
      {
        id: "p-1",
        name: "forge-1-incus-container",
        type: "incus/container",
        facet: "host.ff.prov.incus-container",
        node: HOST_ID,
        settings: {},
        secrets: [],
        health: { state: "ready", details: [{ label: "Incus", value: "6.0.0" }], choices: {} },
        resources: 1,
        createdAt: t0,
        level: "manage",
      },
    ],
    provisionerTypes: [
      {
        type: "incus/container",
        facet: "host.ff.prov.incus-container",
        node: HOST_ID,
        description: {
          type: "incus/container",
          label: "Incus containers",
          settings: [{ name: "socket", label: "Socket", kind: "path", required: false }],
          secrets: [],
          kinds: [
            {
              kind: "machine",
              label: "Container",
              arguments: [
                {
                  name: "image",
                  label: "Image",
                  kind: "text",
                  required: false,
                  default: { variant: "text", value: "rookery-machine" },
                },
              ],
              capabilities: ["bootstrap", "power", "exec"],
              actions: [],
            },
          ],
          actions: [],
          collections: [],
        },
      },
    ],
    resources: [
      {
        id: "r-1",
        name: "ct-1",
        kind: "machine",
        provisioner: "p-1",
        host: HOST_ID,
        externalId: "ct-1",
        state: "running",
        address: "10.77.0.5",
        endpoints: [],
        arguments: {},
        secrets: [],
        createdAt: t0,
        level: "manage",
      },
    ],
    screen: { lines: ["$ "], cursorRow: 0, cursorCol: 2, size: { cols: 80, rows: 24 }, offset: 0 },
    typed: [],
    profiles: [
      {
        host: HOST_ID,
        revision: 1,
        type: "managed",
        features: [],
        settings: {},
        updatedAt: t0,
        updatedBy: "user:ada",
      },
    ],
    catalogue: {
      types: [
        { type: "managed", label: "Managed", description: "Sessions, files, units and logs" },
        { type: "node", label: "Node", description: "Applies a profile and hosts machines" },
        { type: "workstation", label: "Workstation", description: "The whole profile" },
      ],
      settings: [],
      features: [
        {
          feature: "incus/server",
          plugin: "incus",
          label: "Incus server",
          arguments: [],
          types: ["node"],
          requires: [],
          offers: ["vm"],
        },
      ],
    },
    output: {},
    liveFacets: [incusServer],
  }
}

/** A call already done: its items, then its result. */
function doneCall(result: Promise<unknown>, items: unknown[] = []): Call {
  return {
    async *[Symbol.asyncIterator]() {
      for (const i of items) yield i
    },
    result: () => result,
    bytes: async () => new Uint8Array(),
    async *byteChunks() {},
    sendBytes: async () => {},
    cancel() {},
  }
}

/** A stream that yields these items, then waits until it is cancelled, as a watch does. */
function liveCall(items: unknown[]): Call & { cancelled: () => boolean } {
  let stop: () => void = () => {}
  let cancelled = false
  const ended = new Promise<void>((ok) => {
    stop = ok
  })
  return {
    async *[Symbol.asyncIterator]() {
      for (const i of items) yield i
      await ended
      throw new RpcError(Code.cancelled, "cancelled")
    },
    result: async () => {
      await ended
      return null
    },
    bytes: async () => new Uint8Array(),
    async *byteChunks() {},
    sendBytes: async () => {},
    cancel() {
      cancelled = true
      stop()
    },
    cancelled: () => cancelled,
  }
}

export class FakeRpc implements Rpc {
  readonly calls: { facet: string; method: string; input: unknown }[] = []
  readonly handlers = new Map<string, Handler>()
  readonly w: World
  facetNames: string[]
  private listeners = new Set<() => void>()

  constructor(w: World = world(), facets?: string[]) {
    this.w = w
    this.facetNames = facets ?? [
      "rookery.console",
      "rookery.hosts",
      "rookery.mesh",
      "rookery.users",
      "rookery.access",
      "rookery.jobs",
      "rookery.audit",
      "rookery.plugins",
      "rookery.settings",
      "rookery.provisioners",
      "rookery.resources",
      "rookery.profiles",
      `host.${HOST_HEX}`,
    ]
    this.install()
  }

  /** Handles a method of a facet named as its interface; the types are the interface's. */
  on<I extends Iface, M extends MethodOf<I>>(facet: I, method: M, h: Typed<I, M>): this {
    this.handlers.set(`${facet} ${method}`, h as Handler)
    return this
  }

  /** Handles a method of rookery.host, on every host.<hex>. */
  onHost<M extends MethodOf<"rookery.host">>(method: M, h: Typed<"rookery.host", M>): this {
    this.handlers.set(`host ${method}`, h as Handler)
    return this
  }

  /** The watches still open. */
  readonly watches: (Call & { cancelled: () => boolean })[] = []

  called(method: string) {
    return this.calls.filter((c) => c.method === method)
  }

  async call(facet: string, method: string, input?: unknown, _opts?: CallOptions): Promise<unknown> {
    this.calls.push({ facet, method, input })
    if (!this.has(facet)) throw new RpcError(Code.unimplemented, `no facet ${facet}`)
    const h = this.handlers.get(`${facet.startsWith("host.") ? "host" : facet} ${method}`)
    if (!h) throw new RpcError(Code.unimplemented, `${facet} has no ${method}`)
    // Cloned, as a codec would: a view must not see its own later changes to the world through a shared object.
    return structuredClone(await h(input))
  }

  open(facet: string, method: string, input?: unknown, opts?: CallOptions): Call {
    if (method === "Jobs.watch") {
      this.calls.push({ facet, method, input })
      return doneCall(Promise.resolve(null), [])
    }
    if (method === "Hosts.watch") {
      this.calls.push({ facet, method, input })
      const events: HostEvent[] = [...this.w.hosts.map((h) => ({ variant: "changed" as const, value: structuredClone(h) }))]
      const c = liveCall([...events, { variant: "synced", value: null }])
      this.watches.push(c)
      return c
    }
    if (method === "Sessions.attach") {
      // A process's output, all of it, on byte token 1; then the stream ends, as when its program has ended.
      this.calls.push({ facet, method, input })
      const r = input as { session: string; from?: number }
      const data = new TextEncoder().encode(this.w.output[r.session] ?? "").slice(r.from ?? 0)
      const session = this.w.sessions.find((x) => x.id === r.session)
      return {
        ...doneCall(Promise.resolve({ session, offset: r.from ?? 0, output: 1 })),
        async *byteChunks() {
          if (data.length) yield data
        },
      }
    }
    if (this.w.liveFacets.some((f) => f.name === facet)) {
      // A live facet's stream method: two lines that name its input.
      this.calls.push({ facet, method, input })
      return doneCall(Promise.resolve(null), [`ran ${method}`, JSON.stringify(input)])
    }
    return doneCall(this.call(facet, method, input, opts))
  }

  has(facet: string): boolean {
    return this.facetNames.includes(facet) || this.w.liveFacets.some((f) => f.name === facet)
  }

  facet(name: string): Facet | undefined {
    return this.w.liveFacets.find((f) => f.name === name)
  }

  /** Tells the views that the facets changed. */
  changed() {
    for (const l of this.listeners) l()
  }

  facets(): string[] {
    return [...this.facetNames]
  }

  onChange(cb: () => void): () => void {
    this.listeners.add(cb)
    return () => this.listeners.delete(cb)
  }

  private install() {
    const w = this.w
    const host = (id: string) => {
      const h = w.hosts.find((x) => x.id === id)
      if (!h) throw new RpcError(Code.notFound, "no such host")
      return h
    }
    this.on("rookery.console", "Console.overview", () => ({
      hosts: w.hosts.map((h) => ({ id: h.id, name: h.name, state: h.state, lastSeenAt: h.lastSeenAt })),
      hostCounts: w.hosts.reduce<Record<string, number>>((m, h) => {
        m[h.state] = (m[h.state] ?? 0) + 1
        return m
      }, {}),
      running: w.jobs.filter((j) => j.state === "running").map((j) => ({ id: j.id, kind: j.kind, subject: j.subject })),
      failed: w.jobs.filter((j) => j.state === "failed").map((j) => ({ id: j.id, kind: j.kind, subject: j.subject })),
      unread: 0,
    }))
    this.on("rookery.console", "Console.hostPage", (id: string) => {
      const h = host(id)
      return { host: { id: h.id, name: h.name, state: h.state }, units: [], jobs: [], level: "manage" as const }
    })
    this.on("rookery.hosts", "Hosts.list", () => ({ hosts: w.hosts }))
    this.on("rookery.hosts", "Hosts.get", (id: string) => host(id))
    this.on("rookery.hosts", "Hosts.invite", (r: { name: string; type: HostInfo["type"]; labels: Record<string, string> }) => {
      const h: HostInfo = {
        id: `00000000-0000-4000-8000-${String(w.hosts.length).padStart(12, "0")}`,
        name: r.name,
        facet: "",
        type: r.type,
        state: "pending",
        labels: r.labels,
        behind: false,
        sessions: 0,
        createdAt: t0,
        level: "manage",
        profileRevision: 0,
      }
      w.hosts.push(h)
      return { host: h, invite: { id: "i-h", kind: "host" as const, token: "JOIN-TOKEN-FOR-TEST", expiresAt: t0, uses: 1 } }
    })
    this.on("rookery.mesh", "Ca.status", () => ({
      network: "10.42.0.0/16",
      cas: [
        {
          fingerprint: new Uint8Array([9, 9]),
          name: "rookery",
          role: "online" as const,
          notBefore: t0,
          notAfter: t0,
          groups: [],
          networks: [],
          signing: true,
        },
      ],
      issued: w.certs.length,
      revoked: w.certs.filter((c) => c.revoked).length,
    }))
    this.on("rookery.mesh", "Ca.certificates", () => ({ certificates: w.certs }))
    this.on("rookery.mesh", "Ca.revoke", (r) => {
      const fp = r.target.value
      for (const c of w.certs) if (typeof fp !== "string" && c.fingerprint.join() === fp.join()) c.revoked = true
      return []
    })
    this.on("rookery.mesh", "Invites.list", () => w.invites)
    this.on("rookery.mesh", "Invites.invite", (r) => {
      w.invites.push({
        id: `mi-${w.invites.length}`,
        kind: "person",
        label: r.name ?? "someone",
        createdAt: t0,
        createdBy: "user:ada",
        expiresAt: t0,
        uses: r.uses ?? 1,
      })
      return {
        id: `mi-${w.invites.length - 1}`,
        kind: "person" as const,
        token: "MESH-TOKEN-FOR-TEST",
        expiresAt: t0,
        uses: r.uses ?? 1,
      }
    })
    this.on("rookery.mesh", "Invites.revoke", (id: string) => {
      w.invites = w.invites.filter((i) => i.id !== id)
      return null
    })
    this.on("rookery.users", "Users.me", () => ({ user: w.users[0]!, admin: true, personalSpace: "sp-ada" }))
    this.on("rookery.users", "Users.list", () => ({ users: w.users }))
    this.on("rookery.users", "Users.setDisabled", (r) => {
      const u = w.users.find((x) => x.id === r.id)!
      u.disabled = r.disabled
      return u
    })
    this.on("rookery.users", "Groups.groups", () => w.groups)
    this.on("rookery.users", "Groups.createGroup", (r: { name: string }) => {
      const g: Group = { id: `g-${r.name}`, principal: `group:${r.name}`, name: r.name, builtin: false, members: 0 }
      w.groups.push(g)
      w.members[g.id] = []
      return g
    })
    this.on("rookery.users", "Groups.deleteGroup", (id: string) => {
      w.groups = w.groups.filter((g) => g.id !== id)
      return null
    })
    this.on("rookery.users", "Groups.members", (id: string) => w.users.filter((u) => (w.members[id] ?? []).includes(u.id)))
    this.on("rookery.users", "Groups.addMember", (r: { group: string; user: string }) => {
      w.members[r.group] = [...(w.members[r.group] ?? []), r.user]
      return null
    })
    this.on("rookery.users", "Groups.removeMember", (r: { group: string; user: string }) => {
      w.members[r.group] = (w.members[r.group] ?? []).filter((u) => u !== r.user)
      return null
    })
    this.on("rookery.access", "Access.grants", (resource: string) => ({
      resource,
      grants: w.grants.filter((g) => g.resource === resource),
      inherited: [],
    }))
    this.on("rookery.access", "Access.grant", (r: { resource: string; principal: string; level: Grant["level"] }) => {
      w.grants = w.grants.filter((g) => !(g.resource === r.resource && g.principal === r.principal))
      const g = { ...r, createdAt: t0, createdBy: "user:ada" }
      w.grants.push(g)
      return g
    })
    this.on("rookery.access", "Access.revoke", (r: { resource: string; principal: string }) => {
      w.grants = w.grants.filter((g) => !(g.resource === r.resource && g.principal === r.principal))
      return null
    })
    this.on("rookery.jobs", "Jobs.list", (q: { states?: string[] }) => ({
      jobs: w.jobs.filter((j) => !q?.states?.length || q.states.includes(j.state)),
    }))
    this.on("rookery.jobs", "Jobs.get", (id) => w.jobs.find((j) => j.id === id)!)
    this.on("rookery.jobs", "Jobs.retry", (id: string) => {
      const j = w.jobs.find((x) => x.id === id)!
      const n = { ...j, id: `${id}r`, state: "queued" as const, failure: undefined }
      w.jobs.push(n)
      return n
    })
    this.on("rookery.jobs", "Jobs.cancel", (id: string) => {
      const j = w.jobs.find((x) => x.id === id)!
      j.state = "cancelled"
      return j
    })
    this.on("rookery.audit", "Audit.list", () => ({ entries: w.audit }))
    this.on("rookery.plugins", "Sources.list", () => w.sources)
    this.on("rookery.plugins", "Sources.add", (r: { kind: PluginSource["kind"]; location: string }) => {
      w.sources.push({ id: `s-${w.sources.length + 1}`, kind: r.kind, location: r.location, commit: "", plugins: [] })
      return { source: `s-${w.sources.length}`, job: { id: "j-src", kind: "plugins.source" } }
    })
    this.on("rookery.plugins", "Sources.remove", (id: string) => {
      w.sources = w.sources.filter((s) => s.id !== id)
      return null
    })
    this.on("rookery.plugins", "Sources.check", () => ({ id: "j-check", kind: "plugins.check" }))
    this.on("rookery.plugins", "Sources.accept", () => ({ id: "j-accept", kind: "plugins.update" }))
    this.on("rookery.plugins", "Plugins.list", () => w.plugins)
    this.on("rookery.plugins", "Plugins.get", (id) => {
      const p = w.plugins.find((x) => x.id === id)
      if (!p) throw new RpcError(Code.notFound, `no plugin ${id}`)
      return p
    })
    this.on("rookery.profiles", "Profiles.get", (id) => {
      const p = w.profiles.filter((x) => x.host === id).at(-1)
      if (!p) throw new RpcError(Code.notFound, "no such host")
      return p
    })
    this.on("rookery.profiles", "Profiles.catalogue", () => w.catalogue)
    // The fake's checks: features fit the type, and incus/server's pool is at least 10 GB.
    const check = (d: { type: string; features: { feature: string; arguments: Record<string, { value?: unknown }> }[] }) => {
      const out: Problem[] = []
      if (d.type === "managed" && d.features.length)
        out.push({ path: ["features"], message: "a managed host has no features", code: "invalid" })
      d.features.forEach((u, i) => {
        const f = w.catalogue.features.find((x) => x.feature === u.feature)
        if (!f) out.push({ path: ["features", String(i), "feature"], message: `no feature ${u.feature}`, code: "not_found" })
        else if (!f.types.includes(d.type as never))
          out.push({ path: ["features", String(i), "feature"], message: `${u.feature} is not for a ${d.type}`, code: "invalid" })
        const size = u.arguments.pool_size?.value
        if (u.feature === "incus/server" && typeof size === "number" && size < 10)
          out.push({ path: ["features", String(i), "arguments", "pool_size"], message: "at least 10 GB", code: "invalid" })
      })
      return out
    }
    this.on("rookery.profiles", "Profiles.check", (r) => check(r.profile))
    this.on("rookery.profiles", "Profiles.put", (r) => {
      const cur = w.profiles.filter((x) => x.host === r.host).at(-1)!
      if (r.base !== cur.revision) throw new RpcError(Code.cancelled + 9, "the profile changed")
      const probs = check(r.profile)
      if (probs.length) throw new RpcError(Code.invalidArgument, probs[0]!.message)
      const p: Profile = { ...r.profile, host: r.host, revision: cur.revision + 1, updatedAt: t0, updatedBy: "user:ada" }
      w.profiles.push(p)
      return p
    })
    this.on("rookery.plugins", "Plugins.review", (r: { plugins: string[] }) =>
      r.plugins.map((id) => ({
        plugin: id,
        label: id,
        version: "1.0.0",
        permissions: ["machines:apply"],
        requires: { rookery: "^1.0.0" },
        definition: {
          features: [],
          collections: [],
          webhooks: [],
          migrates: false,
          connections: [],
          schedules: [],
          spaceKinds: [],
          migratesData: false,
        },
        digest: new Uint8Array(32),
      })),
    )
    this.on("rookery.plugins", "Plugins.install", () => ({ id: "j-install", kind: "plugins.install" }))
    this.on("rookery.plugins", "Plugins.uninstall", () => ({ id: "j-uninstall", kind: "plugins.uninstall" }))
    this.on("rookery.plugins", "Plugins.setEnabled", (r: { plugin: string; enabled: boolean }) => {
      const p = w.plugins.find((x) => x.id === r.plugin)!
      p.state = r.enabled ? "active" : "disabled"
      return p
    })
    this.on("rookery.plugins", "Webhooks.list", () => w.webhooks)
    this.on("rookery.plugins", "Webhooks.setSecret", (r: { plugin: string; name: string }) => {
      const h = w.webhooks.find((x) => x.plugin === r.plugin && x.name === r.name)!
      h.hasSecret = true
      h.ready = true
      return null
    })
    this.on("rookery.provisioners", "Provisioners.list", () => w.provisioners)
    this.on("rookery.provisioners", "Provisioners.types", () => w.provisionerTypes)
    this.on("rookery.provisioners", "Provisioners.check", (r: { id: string }) => {
      const p = w.provisioners.find((x) => x.id === r.id)!
      return p.health!
    })
    this.on("rookery.provisioners", "Provisioners.register", (r: { name: string; facet: string }) => {
      const t = w.provisionerTypes.find((x) => x.facet === r.facet)!
      const p: ProvisionerInfo = {
        id: `p-${w.provisioners.length + 1}`,
        name: r.name,
        type: t.type,
        facet: r.facet,
        settings: {},
        secrets: [],
        resources: 0,
        createdAt: t0,
        level: "manage",
      }
      w.provisioners.push(p)
      return p
    })
    this.on("rookery.provisioners", "Provisioners.remove", (id: string) => {
      w.provisioners = w.provisioners.filter((x) => x.id !== id)
      return null
    })
    this.on("rookery.resources", "Resources.list", () => ({ resources: w.resources }))
    this.on("rookery.resources", "Resources.create", (r: { name: string; kind: string; provisioner: string; host?: unknown }) => {
      const x: Resource = {
        id: `r-${w.resources.length + 1}`,
        name: r.name,
        kind: r.kind,
        provisioner: r.provisioner,
        state: "pending",
        endpoints: [],
        arguments: {},
        secrets: [],
        createdAt: t0,
        level: "manage",
      }
      w.resources.push(x)
      return { resource: x.id, job: { id: "j-make", kind: "resources.create" } }
    })
    this.on("rookery.resources", "Resources.destroy", (id: string) => {
      w.resources = w.resources.filter((x) => x.id !== id)
      return { id: "j-destroy", kind: "resources.destroy" }
    })
    this.on("rookery.resources", "Resources.setPower", (r: { id: string; state: "running" | "stopped" }) => {
      w.resources.find((x) => x.id === r.id)!.state = r.state
      return { id: "j-power", kind: "resources.power" }
    })
    this.on("rookery.resources", "Resources.act", () => ({
      variant: "value" as const,
      value: {
        variant: "map" as const,
        value: {
          exit: { variant: "int" as const, value: 0 },
          stdout: { variant: "text" as const, value: "ct-1\n" },
          stderr: { variant: "text" as const, value: "" },
        },
      },
    }))
    this.on("rookery.settings", "Settings.list", (r: { namespace: string }) =>
      w.settings.filter((s) => s.namespace === r.namespace),
    )
    this.on("rookery.settings", "Settings.set", (r: { namespace: string; key: string; value: Setting["value"] }) => {
      const s = w.settings.find((x) => x.namespace === r.namespace && x.key === r.key)!
      s.value = r.value
      return null
    })
    this.onHost("Host.status", () => ({
      id: HOST_ID,
      hostname: "web-1",
      version: "0.1.0",
      os: { name: "Debian", version: "13", arch: "amd64", kernel: "6.12" },
      bootedAt: t0,
      type: "managed" as const,
      features: [],
      roots: [{ path: "/srv", writable: true }],
      sessions: w.sessions.length,
    }))
    this.onHost("Host.stats", () => ({
      at: t0,
      load: [0.1, 0.2, 0.3],
      cpus: 4,
      cpu: 0.1,
      memory: { total: 8e9, used: 2e9, available: 6e9 },
      swap: { total: 0, used: 0, available: 0 },
      filesystems: [],
      network: [],
      gpus: [],
      units: { active: 10, failed: 0, inactive: 2 },
      uptimeMs: 3600_000,
    }))
    this.onHost("Host.update", () => {
      const s: Session = {
        id: `sess-${w.sessions.length + 1}`,
        kind: "process",
        title: "Update the system",
        command: ["update"],
        account: "root",
        owner: "user:ada",
        participants: ["user:ada"],
        action: "Host.update",
        state: "running",
        startedAt: t0,
        outputBytes: 0,
      }
      w.sessions.push(s)
      return s
    })
    this.onHost("Host.power", () => null)
    this.onHost("Sessions.list", () => w.sessions)
    this.onHost("Sessions.get", (id) => {
      const x = w.sessions.find((s) => s.id === id)
      if (!x) throw new RpcError(Code.notFound, "no such session")
      return x
    })
    this.onHost("Sessions.output", (r) => {
      const all = new TextEncoder().encode(w.output[r.session] ?? "")
      const from = r.from ?? 0
      return { data: all.slice(from), from, next: all.length, ended: true }
    })
    this.onHost("Sessions.listAll", () => w.sessions)
    this.onHost("Sessions.open", () => {
      const s: Session = {
        id: `sess-${w.sessions.length + 1}`,
        kind: "terminal",
        command: ["bash"],
        account: "ada",
        owner: "user:ada",
        participants: ["user:ada"],
        state: "running",
        startedAt: t0,
        outputBytes: 0,
      }
      w.sessions.push(s)
      return s
    })
    this.onHost("Sessions.screen", () => w.screen)
    this.onHost("Sessions.write", (r: { data: Uint8Array }) => {
      w.typed.push(r.data)
      const text = new TextDecoder().decode(r.data)
      const line = w.screen.lines[w.screen.cursorRow] + text
      w.screen = { ...w.screen, lines: [line], cursorCol: line.length, offset: w.screen.offset + 1 }
      return null
    })
    this.onHost("Sessions.resize", () => null)
    this.onHost("Sessions.close", () => null)
    this.onHost("Files.list", (r) => ({
      path: r.path,
      entries:
        r.path === "/srv" ? [{ path: "/srv/README.txt", kind: "file" as const, size: 6, mode: 0o644, modifiedAt: t0 }] : [],
    }))
  }
}
