// A fake of Rookery's facets for the console's tests: a small world (a host, people, groups, grants, the mesh,
// jobs, plugins) that the handlers read and change, and a record of every call.

import type {
  AuditEntry,
  CertificateInfo,
  Grant,
  Group,
  HostInfo,
  InviteInfo,
  Job,
  PluginInfo,
  PluginSource,
  ProvisionerInfo,
  ProvisionerType,
  Resource,
  Screen,
  Session,
  Setting,
  User,
  Webhook,
} from "../src/api"
import type { Call, CallOptions, FacetMethod, Rpc } from "../src/rpc"
import { Code, RpcError } from "../src/rpc"

export const HOST_ID = "0f7c2a9e-1b3d-4c5e-8f60-123456789abc"
export const HOST_HEX = HOST_ID.replace(/-/g, "")
const t0 = new Date("2026-11-01T10:00:00Z")

type Handler = (input: any) => unknown | Promise<unknown>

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
              packages: [],
              offers: [{ type: "vm", label: "Incus VM" }],
            },
          ],
          collections: [],
          webhooks: [],
          migrates: false,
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
        createdAt: t0,
        level: "manage",
      },
    ],
    screen: { lines: ["$ "], cursorRow: 0, cursorCol: 2, size: { cols: 80, rows: 24 }, offset: 0 },
    typed: [],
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
    sendBytes: async () => {},
    cancel() {},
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
      `host.${HOST_HEX}`,
      `host.${HOST_HEX}.f.docker.engine`,
    ]
    this.facetMethods.set(`host.${HOST_HEX}.f.docker.engine`, [
      { name: "Feature.state", help: "What the host's last apply made of the feature." },
      { name: "Actions.status", label: "Docker", help: "The version of the Docker engine." },
    ])
    this.install()
  }

  on(facet: string, method: string, h: Handler): this {
    this.handlers.set(`${facet} ${method}`, h)
    return this
  }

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
    return doneCall(this.call(facet, method, input, opts))
  }

  has(facet: string): boolean {
    return this.facetNames.includes(facet)
  }

  facets(): string[] {
    return [...this.facetNames]
  }

  /** The methods of the facets the world gives some, such as a host's feature facets. */
  facetMethods = new Map<string, FacetMethod[]>()

  methods(facet: string): FacetMethod[] {
    return this.facetMethods.get(facet) ?? []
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
      return { host: { id: h.id, name: h.name, state: h.state }, jobs: [], level: "manage" }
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
      }
      w.hosts.push(h)
      return { host: h, invite: { id: "i-h", kind: "host", token: "JOIN-TOKEN-FOR-TEST", expiresAt: t0, uses: 1 } }
    })
    this.on("rookery.mesh", "Ca.status", () => ({
      network: "10.42.0.0/16",
      cas: [
        {
          fingerprint: new Uint8Array([9, 9]),
          name: "rookery",
          role: "online",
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
    this.on("rookery.mesh", "Ca.revoke", (r: { target: { variant: string; value: Uint8Array } }) => {
      for (const c of w.certs) if (c.fingerprint.join() === r.target.value.join()) c.revoked = true
      return null
    })
    this.on("rookery.mesh", "Invites.list", () => w.invites)
    this.on("rookery.mesh", "Invites.invite", (r: { name?: string; uses?: number }) => {
      w.invites.push({
        id: `mi-${w.invites.length}`,
        kind: "person",
        label: r.name ?? "someone",
        createdAt: t0,
        createdBy: "user:ada",
        expiresAt: t0,
        uses: r.uses ?? 1,
      })
      return { id: `mi-${w.invites.length - 1}`, kind: "person", token: "MESH-TOKEN-FOR-TEST", expiresAt: t0, uses: r.uses ?? 1 }
    })
    this.on("rookery.mesh", "Invites.revoke", (id: string) => {
      w.invites = w.invites.filter((i) => i.id !== id)
      return null
    })
    this.on("rookery.users", "Users.me", () => ({ user: w.users[0], admin: true }))
    this.on("rookery.users", "Users.list", () => ({ users: w.users }))
    this.on("rookery.users", "Users.setDisabled", (r: { id: string; disabled: boolean }) => {
      const u = w.users.find((x) => x.id === r.id)
      if (u) u.disabled = r.disabled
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
    this.on("rookery.jobs", "Jobs.get", (id: string) => w.jobs.find((j) => j.id === id))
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
    this.on("rookery.plugins", "Plugins.review", (r: { plugins: string[] }) =>
      r.plugins.map((id) => ({
        plugin: id,
        label: id,
        version: "1.0.0",
        permissions: ["machines:apply"],
        requires: { rookery: "^1.0.0" },
        definition: { features: [], collections: [], webhooks: [], migrates: false },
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
      return p.health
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
      variant: "value",
      value: {
        variant: "map",
        value: {
          exit: { variant: "int", value: 0 },
          stdout: { variant: "text", value: "ct-1\n" },
          stderr: { variant: "text", value: "" },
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
    this.on("host", "Host.status", () => ({
      id: HOST_ID,
      hostname: "web-1",
      version: "0.1.0",
      os: { name: "Debian", version: "13", arch: "amd64", kernel: "6.12" },
      bootedAt: t0,
      type: "managed",
      features: [],
      roots: [{ path: "/srv", writable: true }],
      sessions: w.sessions.length,
    }))
    this.on("host", "Host.stats", () => ({
      at: t0,
      load: [0.1, 0.2, 0.3],
      cpus: 4,
      cpu: 0.1,
      memory: { total: 8e9, used: 2e9, available: 6e9 },
      swap: { total: 0, used: 0, available: 0 },
      filesystems: [],
      units: { active: 10, failed: 0, inactive: 2 },
      uptimeMs: 3600_000,
    }))
    this.on("host", "Host.update", () => {
      const s: Session = {
        id: `sess-${w.sessions.length + 1}`,
        kind: "process",
        title: "Update the system",
        command: ["update"],
        account: "root",
        owner: "user:ada",
        action: "Host.update",
        state: "running",
        startedAt: t0,
        outputBytes: 0,
      }
      w.sessions.push(s)
      return s
    })
    this.on("host", "Host.power", () => null)
    this.on("host", "Sessions.list", () => w.sessions)
    this.on("host", "Sessions.listAll", () => w.sessions)
    this.on("host", "Sessions.open", () => {
      const s: Session = {
        id: `sess-${w.sessions.length + 1}`,
        kind: "terminal",
        command: ["bash"],
        account: "ada",
        owner: "user:ada",
        state: "running",
        startedAt: t0,
        outputBytes: 0,
      }
      w.sessions.push(s)
      return s
    })
    this.on("host", "Sessions.screen", () => w.screen)
    this.on("host", "Sessions.write", (r: { data: Uint8Array }) => {
      w.typed.push(r.data)
      const text = new TextDecoder().decode(r.data)
      const line = w.screen.lines[w.screen.cursorRow] + text
      w.screen = { ...w.screen, lines: [line], cursorCol: line.length, offset: w.screen.offset + 1 }
      return null
    })
    this.on("host", "Sessions.resize", () => null)
    this.on("host", "Sessions.close", () => null)
    this.on("host", "Files.list", (r: { path: string }) => ({
      path: r.path,
      entries: r.path === "/srv" ? [{ path: "/srv/README.txt", kind: "file", size: 6, mode: 0o644, modifiedAt: t0 }] : [],
    }))
  }
}
