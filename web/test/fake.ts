// A fake of Rookery's facets for the console's tests: a small world (a host, people, groups, grants, the mesh,
// jobs, plugins) that the handlers read and change, and a record of every call.

import type { TypeRef } from "@aiviarium/sparrow"
import type {
  Account,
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
  Machine,
  MethodOf,
  Out,
  PluginInfo,
  PluginSource,
  Problem,
  Profile,
  ProvisionerInfo,
  Screen,
  Session,
  Setting,
  User,
  Webhook,
} from "../src/api"
import type { Call, CallOptions, Rpc } from "../src/rpc"
import { Code, RpcError } from "../src/rpc"
import { dockerEngine, type Facet, facetBytes, incusServer, incusTypes } from "./facets"

export const HOST_ID = "0f7c2a9e-1b3d-4c5e-8f60-123456789abc"
export const HOST_HEX = HOST_ID.replace(/-/g, "")
export const PROV_FACET = `host.${HOST_HEX}.prov.incus.container`

/** A provisioner facet's schema, the part the console reads: createMachine and its arguments struct. */
function provisionerSchema(): Facet {
  const field = (tag: number, name: string, type: TypeRef, flags: number, annotations = {}) => ({
    tag,
    name,
    type,
    flags,
    annotations,
  })
  return {
    id: 0,
    name: PROV_FACET,
    version: "1.0.0",
    types: [
      {
        kind: "struct",
        id: 1024,
        name: "Arguments",
        flags: 0,
        annotations: {},
        fields: [
          field(0, "image", [2, 6], 1, { "rookery.ui.label": "Image", "rookery.ui.default": "rookery-machine" }),
          field(1, "nesting", [2, 1], 1, { "rookery.ui.label": "Nesting" }),
        ],
      },
      {
        kind: "struct",
        id: 1025,
        name: "CreateMachine",
        flags: 0,
        annotations: {},
        fields: [field(0, "token", 9, 0), field(1, "name", 6, 0), field(2, "arguments", 1024, 0)],
      },
    ],
    services: [
      {
        id: 0,
        name: "Provisioner",
        annotations: {},
        methods: [{ id: 100, name: "createMachine", input: 1025, output: [3, 131], errors: [], flags: 0x10, annotations: {} }],
      },
    ],
    sigils: [],
    implements: null,
    retired: [],
    annotations: {},
  } as Facet
}
/** The part of rookery.host@1 the Files view looks for: a rookeryd whose file methods can act as another account. */
export function hostFilesAsSchema(): Facet {
  const m = (id: number, name: string) => ({ id, name, input: 0, output: 0, errors: [], flags: 0, annotations: {} })
  return {
    id: 0,
    name: `host.${HOST_HEX}`,
    version: "1.0.0",
    types: [],
    services: [{ id: 3, name: "Files", annotations: {}, methods: [m(41, "list"), m(94, "accounts"), m(96, "listAs")] }],
    sigils: [],
    implements: null,
    retired: [],
    annotations: {},
  } as Facet
}
const t0 = new Date("2026-11-01T10:00:00Z")

type Handler = (input: any) => unknown | Promise<unknown>
type Typed<I extends Iface, M extends MethodOf<I>> = (input: In<I, M>) => Out<I, M> | Promise<Out<I, M>>

export interface World {
  hosts: HostInfo[]
  users: User[]
  /** The identity provider's accounts; null when Rookery does not manage them. */
  accounts: Account[] | null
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
  /** The provisioner facets' schemas, by name. */
  schemas: Record<string, Facet>
  machines: Machine[]
  screen: Screen
  typed: Uint8Array[]
  profiles: Profile[]
  catalogue: Catalogue
  /** What each process session wrote. */
  output: Record<string, string>
  /** Live facets beside the platform's, such as a feature's, by name. */
  liveFacets: Facet[]
  /** Whether hosts update their rookeryd as they link. */
  autoUpdate: boolean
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
    accounts: [
      {
        subject: "ada",
        principal: "user:ada",
        name: "Ada",
        login: "ada@example.com",
        email: "ada@example.com",
        state: "active",
        machine: false,
      },
      { subject: "eve", principal: "user:eve", name: "Eve", login: "eve@example.com", state: "initial", machine: false },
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
              hostTypes: ["nest"],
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
        key: "incus.pool",
        value: { variant: "text", value: "default" },
        from: "global",
      },
    ],
    sessions: [],
    provisioners: [
      {
        facet: PROV_FACET,
        type: "incus/container",
        node: HOST_ID,
        label: "Incus containers",
        machines: 1,
        level: "manage",
      },
    ],
    schemas: { [PROV_FACET]: provisionerSchema() },
    machines: [
      {
        id: "r-1",
        name: "ct-1",
        provisioner: PROV_FACET,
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
        { type: "nest", label: "Nest", description: "Applies a profile and hosts machines" },
        { type: "workstation", label: "Workstation", description: "The whole profile" },
      ],
      role: new Uint8Array(),
      features: [
        {
          feature: "incus/server",
          plugin: "incus",
          label: "Incus server",
          facet: new Uint8Array(),
          types: ["nest"],
          requires: [],
          offers: ["vm"],
          recommended: ["nest"],
        },
        {
          feature: "incus/backup",
          plugin: "incus",
          label: "Incus backups",
          description: "Backs up the machines every night",
          facet: new Uint8Array(),
          types: ["nest"],
          requires: ["incus/server"],
          offers: [],
        },
        {
          feature: "workstation/desktop",
          plugin: "workstation",
          label: "Shared desktop",
          facet: new Uint8Array(),
          types: ["workstation"],
          requires: [],
          offers: [],
          recommended: ["workstation"],
        },
      ],
    },
    output: {},
    liveFacets: [incusServer],
    autoUpdate: true,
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
      "rookery.release",
      "rookery.mesh",
      "rookery.users",
      "rookery.access",
      "rookery.jobs",
      "rookery.audit",
      "rookery.plugins",
      "rookery.settings",
      "rookery.provisioners",
      "rookery.machines",
      "rookery.profiles",
      `host.${HOST_HEX}`,
      `host.${HOST_HEX}.f.docker.engine`,
      PROV_FACET,
    ]
    this.w.schemas[`host.${HOST_HEX}.f.docker.engine`] = dockerEngine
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
    if (method === "Sessions.watch") {
      this.calls.push({ facet, method, input })
      const c = liveCall([{ kind: "snapshot", sessions: structuredClone(this.w.sessions) }])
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
    if (facet.includes(".f.") || this.w.liveFacets.some((f) => f.name === facet)) {
      // A live facet's stream method: two lines that name its input.
      this.calls.push({ facet, method, input })
      return doneCall(Promise.resolve(`ran ${method}`), [`ran ${method}`, JSON.stringify(input)])
    }
    return doneCall(this.call(facet, method, input, opts))
  }

  has(facet: string): boolean {
    return this.facetNames.includes(facet) || this.w.liveFacets.some((f) => f.name === facet)
  }

  /** Tells the views that the facets changed. */
  changed() {
    for (const l of this.listeners) l()
  }

  facets(): string[] {
    return [...this.facetNames]
  }

  schema(facet: string): Facet | undefined {
    if (!this.has(facet)) return undefined
    return this.w.schemas[facet] ?? this.w.liveFacets.find((f) => f.name === facet)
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
    this.on("rookery.hosts", "Actions.updateRookeryd", () => ({ id: "j-update", kind: "hosts.updateRookeryd" }))
    this.on("rookery.release", "Release.current", () => ({ version: "2.0.0", builds: [], autoUpdate: w.autoUpdate }))
    this.on("rookery.release", "Release.setAutoUpdate", (on: boolean) => {
      w.autoUpdate = on
      return { version: "2.0.0", builds: [], autoUpdate: on }
    })
    this.on("rookery.hosts", "Hosts.get", (id: string) => host(id))
    const pending = (r: { name: string; type: HostInfo["type"]; labels: Record<string, string> }) => {
      if (w.hosts.some((h) => h.name === r.name)) throw new RpcError(Code.alreadyExists, `a host named ${r.name} exists`)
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
      return h
    }
    const job = (kind: string, state: Job["state"], failure?: string) => {
      const j: Job = { ...w.jobs[0]!, id: `j-${kind}-${w.jobs.length}`, kind, state }
      delete j.failure
      if (failure) j.failure = { status: 9, message: failure }
      w.jobs.push(j)
      return { id: j.id, kind: j.kind }
    }
    this.on("rookery.hosts", "Hosts.invite", (r) => {
      const h = pending(r)
      const expiresAt = new Date(Date.now() + 3600_000)
      const token = "JOIN-TOKEN-FOR-TEST"
      const cloudInit = `#cloud-config\nhostname: ${r.name}\nruncmd:\n  - [sh, -c, 'curl -fsSL https://raw.githubusercontent.com/aiviarium/rookery/main/install.sh | sh -s -- host ${token}']\n`
      return { host: h, invite: { id: "i-h", kind: "host" as const, token, expiresAt, uses: 1 }, cloudInit }
    })
    this.on("rookery.hosts", "Hosts.sshKey", () => ({
      publicKey: "ssh-ed25519 AAAAC3NzaFAKE rookery",
      fingerprint: "SHA256:serverkeyfingerprint",
    }))
    this.on("rookery.hosts", "Hosts.probe", (r) => {
      if (r.address === "unreachable") throw new RpcError(Code.failedPrecondition, "cannot read the host key: connection refused")
      return {
        address: r.address.includes(":") ? r.address : `${r.address}:${r.port ?? 22}`,
        algorithm: "ssh-ed25519",
        fingerprint: "SHA256:hostkeyfingerprint",
        known: r.address === "known.example",
        changed: r.address === "changed.example",
        knownHostsFile: "/var/lib/rookery/serve/ssh/known_hosts",
      }
    })
    this.on("rookery.hosts", "Hosts.add", (r) => {
      const h = pending(r)
      // The fake's SSH works when the password is "right" or none is given; else the job fails and the host goes.
      const pw = r.password ? new TextDecoder().decode(r.password) : undefined
      if (pw !== undefined && pw !== "right") {
        w.hosts = w.hosts.filter((x) => x.id !== h.id)
        return { host: h, job: job("hosts.add", "failed", "ssh root@host: unable to authenticate") }
      }
      h.state = "online"
      return { host: h, job: job("hosts.add", "succeeded") }
    })
    this.on("rookery.hosts", "Actions.apply", () => job("hosts.apply", "succeeded"))
    this.on("rookery.hosts", "Actions.rollout", () => job("hosts.rollout", "succeeded"))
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
    const accounts = () => {
      if (!w.accounts) throw new RpcError(Code.unavailable, "no directory")
      return w.accounts
    }
    const account = (subject: string) => {
      const a = accounts().find((x) => x.subject === subject)
      if (!a) throw new RpcError(Code.notFound, `no account ${subject}`)
      return a
    }
    this.on("rookery.users", "Directory.directory", () =>
      w.accounts
        ? { available: true, provider: "Zitadel" }
        : { available: false, reason: "people are managed at your OIDC provider" },
    )
    this.on("rookery.users", "Directory.accounts", () => ({
      accounts: accounts().map((a) => ({ ...a, user: w.users.find((u) => u.principal === a.principal) })),
    }))
    this.on("rookery.users", "Directory.invite", (r) => {
      const a: Account = {
        subject: `inv-${r.email}`,
        principal: `user:inv-${r.email}`,
        name: r.name,
        login: r.email,
        email: r.email,
        state: "initial",
        machine: false,
      }
      accounts().push(a)
      return { account: a, link: r.mail ? undefined : "https://id.example/verify?code=INVITE-LINK" }
    })
    this.on("rookery.users", "Directory.setActive", (r) => {
      const a = account(r.subject)
      a.state = r.active ? "active" : "inactive"
      return a
    })
    this.on("rookery.users", "Directory.remove", (subject: string) => {
      account(subject)
      w.accounts = accounts().filter((a) => a.subject !== subject)
      return null
    })
    this.on("rookery.users", "Directory.resetPassword", (r) => {
      account(r.subject)
      return { link: r.mail ? undefined : "https://id.example/password/set?code=RESET-LINK" }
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
    this.on("rookery.plugins", "Sources.accept", () => job("plugins.update", "succeeded"))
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
    const check = (d: { type: string; features: { feature: string; config: Record<string, { value?: unknown }> }[] }) => {
      const out: Problem[] = []
      if (d.type === "managed" && d.features.length)
        out.push({ path: ["features"], message: "a managed host has no features", code: "invalid" })
      d.features.forEach((u, i) => {
        const f = w.catalogue.features.find((x) => x.feature === u.feature)
        if (!f) out.push({ path: ["features", String(i), "feature"], message: `no feature ${u.feature}`, code: "not_found" })
        else if (!f.types.includes(d.type as never))
          out.push({ path: ["features", String(i), "feature"], message: `${u.feature} is not for a ${d.type}`, code: "invalid" })
        const size = u.config.pool_size?.value
        if (u.feature === "incus/server" && typeof size === "number" && size < 10)
          out.push({ path: ["features", String(i), "config", "pool_size"], message: "at least 10 GB", code: "invalid" })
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
    this.on("rookery.plugins", "Plugins.install", () => job("plugins.install", "succeeded"))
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
    this.on("rookery.provisioners", "Provisioners.check", () => ({
      state: "ready" as const,
      details: [{ label: "Incus", value: "6.0.0" }],
    }))
    this.on("rookery.machines", "Machines.list", () => ({ machines: w.machines }))
    this.on("rookery.machines", "Machines.create", (r: { name: string; provisioner: string; host?: unknown }) => {
      const x: Machine = {
        id: `r-${w.machines.length + 1}`,
        name: r.name,
        provisioner: r.provisioner,
        state: "pending",
        endpoints: [],
        arguments: {},
        createdAt: t0,
        level: "manage",
      }
      if (r.host) x.host = HOST_ID
      w.machines.push(x)
      const job = { ...w.jobs[0]!, id: `j-make-${w.machines.length}`, kind: "machines.create", state: "succeeded" as const }
      delete job.failure
      w.jobs.push(job)
      return { machine: x.id, host: x.host, job: { id: job.id, kind: job.kind } }
    })
    this.on("rookery.machines", "Machines.destroy", (id: string) => {
      w.machines = w.machines.filter((x) => x.id !== id)
      return { id: "j-destroy", kind: "machines.destroy" }
    })
    this.on("rookery.machines", "Machines.setPower", (r: { id: string; state: "running" | "stopped" }) => {
      w.machines.find((x) => x.id === r.id)!.state = r.state
      return { id: "j-power", kind: "machines.power" }
    })
    this.on("rookery.machines", "Machines.exec", () => ({
      exit: 0,
      stdout: new TextEncoder().encode("ct-1\n"),
      stderr: new Uint8Array(),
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
      roots: [
        { path: "/srv", writable: true, label: "The agent's home" },
        { path: "/", writable: false, label: "The whole system" },
      ],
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
    this.onHost("Terminals.status", () => ({
      available: true,
      managed: true,
      path: "/var/lib/rookery-hc/hc",
      version: "0.1.22",
      missing: [],
    }))
    this.onHost("Terminals.templates", () => [{ name: "reviewer", description: "Reviews a change", command: "claude" }])
    this.onHost("Terminals.run", (r) => {
      const s: Session = {
        id: `sess-${w.sessions.length + 1}`,
        kind: "terminal",
        command: [...r.command, ...(r.template ? [r.template] : []), ...(r.task ? [r.task] : [])],
        account: "agent",
        owner: "user:ada",
        participants: ["user:ada"],
        state: "running",
        startedAt: t0,
        outputBytes: 0,
        lasting: true,
      }
      w.sessions.push(s)
      return s
    })
    this.onHost("Terminals.interrupt", () => ({ outcome: "stopped", key: "esc" }))
    this.onHost("Sessions.close", () => null)
    this.onHost("Files.accounts", () => [
      { name: "root", user: "root", uid: 0, home: "/root", roots: [{ path: "/", writable: true, label: "The whole system" }] },
      {
        name: "agent",
        user: "agent",
        uid: 1000,
        home: "/srv",
        roots: [{ path: "/srv", writable: true, label: "The agent's home" }],
      },
      {
        name: "ada",
        user: "ada",
        uid: 1001,
        home: "/home/ada",
        roots: [
          { path: "/home/ada", writable: true, label: "The home of ada" },
          { path: "/", writable: false, label: "The whole system" },
        ],
      },
    ])
    this.onHost("Files.listAs", (r) => ({
      path: r.path,
      entries: r.path === "/" ? [{ path: "/etc", kind: "directory" as const, size: 0, mode: 0o755, modifiedAt: t0 }] : [],
    }))
    this.onHost("Files.list", (r) => ({
      path: r.path,
      entries:
        r.path === "/srv"
          ? [{ path: "/srv/README.txt", kind: "file" as const, size: 6, mode: 0o644, modifiedAt: t0 }]
          : r.path === "/etc"
            ? [{ path: "/etc/hostname", kind: "file" as const, size: 6, mode: 0o644, modifiedAt: t0 }]
            : [],
    }))
  }
}
