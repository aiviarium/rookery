// The SDK's host runtime names the server's methods as Rookery's JSON-RPC did ("storage.set"). The
// bridge turns each into a call of the platform facet that serves it now (rookery.storage
// Storage.set), with the token that says which plugin calls and for whom, and turns the answer back
// into the shape the runtime expects. What has no facet yet answers UNAVAILABLE, naming the facet a
// host half would use.
import { type Session, SparrowError } from "@aiviarium/sparrow"
import { RookeryError } from "@rookery/sdk/errors"
import { fromValue, fromValueMap, toValue, toValueMap } from "@rookery/sdk/value"
import { TOKEN } from "./schema"

type P = Record<string, any>

/** One bridged method: the facet and method it calls, and how to shape input and output. */
interface Route {
  facet: string
  method: string
  input(p: P, plugin: string): unknown
  output?(out: any, p: P): unknown
}

const scopeOf = (p: P) => (p.scope === "space" || p.scope === "user" ? p.scope : "global")

const storageKey = (p: P, plugin: string) => ({
  namespace: plugin,
  scope: scopeOf(p),
  ...(p.space ? { space: p.space } : {}),
  key: String(p.key),
})

const ROUTES: Record<string, Route> = {
  "storage.get": {
    facet: "rookery.storage",
    method: "get",
    input: storageKey,
    output: (e, p) => ({
      key: p.key,
      value: e ? fromValue(e.value) : null,
      revision: e ? Number(e.revision) : 0,
    }),
  },
  "storage.set": {
    facet: "rookery.storage",
    method: "set",
    input: (p, plugin) => ({
      key: storageKey(p, plugin),
      value: toValue(p.value),
      ...(p.revision !== undefined ? { ifRevision: p.revision } : {}),
    }),
    output: (rev) => ({ revision: Number(rev) }),
  },
  "storage.delete": {
    facet: "rookery.storage",
    method: "delete",
    input: (p, plugin) => ({ key: storageKey(p, plugin) }),
    output: (had) => ({ deleted: had === true }),
  },
  "storage.list": {
    facet: "rookery.storage",
    method: "list",
    input: (p, plugin) => ({
      namespace: plugin,
      scope: scopeOf(p),
      ...(p.space ? { space: p.space } : {}),
      prefix: String(p.prefix ?? ""),
    }),
    output: (page) => ({
      entries: page.entries.map((e: any) => ({
        key: e.key,
        value: fromValue(e.value),
        revision: Number(e.revision),
      })),
    }),
  },
  "jobs.enqueue": {
    facet: "rookery.jobs",
    method: "enqueue",
    input: (p) => ({
      kind: String(p.kind),
      params: toValueMap(p.params ?? {}),
      ...(p.subject ? { subject: p.subject } : {}),
      ...(p.dedupeKey ? { idempotencyKey: p.dedupeKey } : {}),
      ...(p.delayMs ? { runAt: new Date(Date.now() + Number(p.delayMs)) } : {}),
    }),
    output: (ref) => ({ id: ref.id ?? ref }),
  },
  "jobs.get": { facet: "rookery.jobs", method: "get", input: (p) => p.id, output: jobOut },
  "jobs.cancel": { facet: "rookery.jobs", method: "cancel", input: (p) => p.id, output: jobOut },
  "leases.acquire": {
    facet: "rookery.jobs",
    method: "acquire",
    input: (p, plugin) => ({ name: String(p.name), holder: plugin, ttlMs: Number(p.ttlMs ?? 30_000) }),
    output: leaseOut,
  },
  "leases.renew": {
    facet: "rookery.jobs",
    method: "renew",
    input: (p) => ({ name: String(p.name), fence: Number(p.fence), ttlMs: Number(p.ttlMs ?? 30_000) }),
    output: leaseOut,
  },
  "leases.release": {
    facet: "rookery.jobs",
    method: "release",
    input: (p) => ({ name: String(p.name), fence: Number(p.fence) }),
    output: () => ({}),
  },
  "topics.publish": {
    facet: "rookery.topics",
    method: "publish",
    input: (p) => ({ topic: String(p.topic), messages: [toValue(p.payload ?? null)] }),
    output: (o) => ({ seq: Number(o.first) }),
  },
  "events.publish": {
    facet: "rookery.events",
    method: "publish",
    input: (p, plugin) => ({
      name: String(p.name).includes(".") ? String(p.name) : `${plugin}.${p.name}`,
      payload: toValue(p.payload ?? null),
      audience: { variant: "everyone", value: null },
    }),
    output: (o) => ({ delivered: Number(o.delivered) }),
  },
  "notify.send": {
    facet: "rookery.notify",
    method: "send",
    input: (p) => ({
      to: String(p.to ?? p.user ?? ""),
      kind: String(p.kind ?? "notice"),
      title: String(p.title ?? ""),
      ...(p.body ? { body: String(p.body) } : {}),
      ...(p.link ? { link: String(p.link) } : {}),
      data: toValueMap(p.data ?? {}),
      actions: [],
    }),
  },
  "audit.record": {
    facet: "rookery.audit",
    method: "record",
    input: (p) => ({
      action: String(p.action),
      ...(p.subject ? { subject: String(p.subject) } : {}),
      details: toValueMap(p.details ?? {}),
    }),
    output: (seq) => ({ seq: Number(seq) }),
  },
  "access.level": {
    facet: "rookery.access",
    method: "level",
    input: (p) => String(p.resource),
    output: (h) => ({ level: h.level ?? null }),
  },
  "access.levelOf": {
    facet: "rookery.access",
    method: "levelOf",
    input: (p) => ({ principal: String(p.principal), resource: String(p.resource) }),
    output: (h) => ({ level: h.level ?? null }),
  },
  "access.filter": {
    facet: "rookery.access",
    method: "filter",
    input: (p) => ({ resources: p.resources ?? [], level: p.level }),
    output: (rs) => ({ resources: rs }),
  },
  "access.grant": {
    facet: "rookery.access",
    method: "grant",
    input: (p) => ({ resource: String(p.resource), principal: String(p.principal), level: p.level }),
    output: () => ({}),
  },
  "access.revoke": {
    facet: "rookery.access",
    method: "revoke",
    input: (p) => ({ resource: String(p.resource), principal: String(p.principal) }),
    output: () => ({}),
  },
  "access.grants": { facet: "rookery.access", method: "grants", input: (p) => String(p.resource) },
  "secrets.get": {
    facet: "rookery.secrets",
    method: "get",
    input: (p, plugin) => ({ key: secretKey(p, plugin) }).key,
    output: (b: Uint8Array) => ({ value: new TextDecoder().decode(b) }),
  },
  "secrets.set": {
    facet: "rookery.secrets",
    method: "set",
    input: (p, plugin) => ({ key: secretKey(p, plugin), value: new TextEncoder().encode(String(p.value)) }),
    output: () => ({}),
  },
  "secrets.delete": {
    facet: "rookery.secrets",
    method: "delete",
    input: (p, plugin) => secretKey(p, plugin),
    output: () => ({}),
  },
  "secrets.rename": {
    facet: "rookery.secrets",
    method: "rename",
    input: (p, plugin) => ({ key: secretKey(p, plugin), name: String(p.newName) }),
    output: () => ({}),
  },
  "secrets.list": {
    facet: "rookery.secrets",
    method: "list",
    input: (_p, plugin) => ({ namespace: plugin }),
    output: (l) => ({ secrets: l.map((s: any) => ({ name: s.key.name })) }),
  },
  "settings.get": {
    facet: "rookery.settings",
    method: "get",
    input: (p, plugin) => ({ namespace: plugin, key: String(p.key), ...(p.space ? { space: p.space } : {}) }),
    output: (s) => ({ value: s.value === undefined || s.value === null ? null : fromValue(s.value) }),
  },
  "settings.set": {
    facet: "rookery.settings",
    method: "set",
    input: (p, plugin) => ({
      namespace: plugin,
      key: String(p.key),
      scope: p.scope ?? "default",
      ...(p.space ? { space: p.space } : {}),
      value: toValue(p.value),
    }),
    output: () => ({}),
  },
  "settings.reset": {
    facet: "rookery.settings",
    method: "reset",
    input: (p, plugin) => ({
      namespace: plugin,
      key: String(p.key),
      scope: p.scope ?? "default",
      ...(p.space ? { space: p.space } : {}),
    }),
    output: () => ({}),
  },
  ...dataRoutes(),
}

// ---- rookery.data: a plugin's own collections

function coll(p: P, plugin: string) {
  return { namespace: plugin, name: String(p.collection) }
}
function space(p: P) {
  return p.space ? { space: p.space } : {}
}

/** The SDK's filter (FILTER.md) as rookery.data's Where union. */
export function whereOf(w: any): unknown {
  const all: unknown[] = []
  for (const [k, v] of Object.entries(w ?? {})) {
    if (v === undefined) continue
    if (k === "and" || k === "or") {
      if (!Array.isArray(v)) throw new RookeryError("INVALID", `${k} takes a list of filters`)
      all.push({ variant: k, value: v.map(whereOf) })
    } else if (k === "not") {
      all.push({ variant: "not", value: whereOf(v) })
    } else {
      all.push({ variant: "field", value: { field: k, condition: conditionOf(k, v) } })
    }
  }
  return all.length === 1 ? all[0] : { variant: "and", value: all }
}

const OPS = ["eq", "ne", "lt", "lte", "gt", "gte"] as const

function conditionOf(field: string, v: unknown): Record<string, unknown> {
  if (v === null || typeof v !== "object" || v instanceof Date) return { eq: toValue(v) }
  if (Array.isArray(v)) throw new RookeryError("INVALID", `${field}: a list is written { in: [...] }`)
  const c = v as Record<string, unknown>
  const out: Record<string, unknown> = {}
  for (const [op, x] of Object.entries(c)) {
    if (x === undefined) continue
    if ((OPS as readonly string[]).includes(op)) out[op] = toValue(x)
    else if (op === "in" || op === "nin") out[op] = (x as unknown[]).map(toValue)
    else if (op === "contains") out[op] = (Array.isArray(x) ? x : [x]).map(toValue)
    else throw new RookeryError("INVALID", `${field}: ${op} is not an operator`)
  }
  return out
}

function orderOf(o: unknown) {
  return Array.isArray(o)
    ? { field: String(o[0]), descending: o[1] === "desc" }
    : { field: String(o), descending: false }
}

/** A query of the SDK as rookery.data's Query. */
function queryOf(p: P, plugin: string) {
  const q = (p.query ?? {}) as P
  return {
    collection: coll(p, plugin),
    spaces: q.spaces ?? [],
    ...(q.where ? { where: whereOf(q.where) } : {}),
    ...(q.search ? { search: String(q.search) } : {}),
    orderBy: (q.orderBy ?? []).map(orderOf),
    select: q.select ?? [],
    include: q.include ?? [],
    trashed: !!q.trashed,
    ...(q.limit ? { limit: q.limit } : {}),
    ...(q.after ? { after: new TextEncoder().encode(String(q.after)) } : {}),
  }
}

/** A row of rookery.data as the SDK's flat row: its fields beside the system ones. */
export function rowOf(r: any): Record<string, unknown> {
  if (!r) return r
  const iso = (t: unknown) => (t instanceof Date ? t.toISOString() : (t ?? null))
  return {
    ...fromValueMap(r.values),
    id: r.id,
    rev: Number(r.rev ?? 0),
    ...(r.space ? { spaceId: r.space } : {}),
    ...(r.user ? { userId: r.user } : {}),
    ...(r.seq !== undefined && r.seq !== null ? { seq: Number(r.seq) } : {}),
    createdAt: iso(r.createdAt),
    createdBy: r.createdBy ?? null,
    updatedAt: iso(r.updatedAt ?? r.createdAt),
    updatedBy: r.updatedBy ?? null,
    ...(r.deletedAt ? { deletedAt: iso(r.deletedAt) } : {}),
  }
}

function pageOf(pg: any) {
  return { rows: (pg.rows ?? []).map(rowOf), next: pg.next ? new TextDecoder().decode(pg.next) : null }
}

function dataRoutes(): Record<string, Route> {
  return {
    "data.find": { facet: "rookery.data", method: "find", input: queryOf, output: pageOf },
    "data.scan": { facet: "rookery.data", method: "find", input: queryOf, output: pageOf },
    "data.search": {
      facet: "rookery.data",
      method: "find",
      input: (p, plugin) =>
        queryOf({ ...p, query: { where: p.where, search: p.text, limit: p.limit } }, plugin),
      output: pageOf,
    },
    "data.count": {
      facet: "rookery.data",
      method: "count",
      input: (p, plugin) => {
        const { orderBy, select, include, limit, after, ...q } = queryOf(p, plugin) as P
        return q
      },
      output: (n) => ({ count: Number(n) }),
    },
    "data.get": {
      facet: "rookery.data",
      method: "get",
      input: (p, plugin) => ({ collection: coll(p, plugin), ids: [p.id], trashed: !!p.trashed }),
      output: (rows) => ({ row: rows?.length ? rowOf(rows[0]) : null }),
    },
    "data.insert": {
      facet: "rookery.data",
      method: "insert",
      input: (p, plugin) => ({
        collection: coll(p, plugin),
        ...space(p),
        values: toValueMap(p.values ?? {}),
      }),
      output: (r) => ({ row: rowOf(r) }),
    },
    "data.update": {
      facet: "rookery.data",
      method: "update",
      input: (p, plugin) => ({
        collection: coll(p, plugin),
        id: p.id,
        patch: toValueMap(p.patch ?? {}),
        ops: (p.ops ?? []).map((o: P) => ({
          field: String(o.field),
          op: String(o.op),
          ...(o.value !== undefined ? { value: toValue(o.value) } : {}),
        })),
        ...(p.rev !== undefined && p.rev !== null ? { ifRev: p.rev } : {}),
      }),
      output: (r) => ({ row: rowOf(r) }),
    },
    "data.upsert": {
      facet: "rookery.data",
      method: "upsert",
      input: (p, plugin) => ({
        collection: coll(p, plugin),
        ...space(p),
        on: p.on ?? [],
        values: toValueMap(p.values ?? {}),
      }),
      output: (r) => ({ row: rowOf(r) }),
    },
    "data.delete": {
      facet: "rookery.data",
      method: "delete",
      input: (p, plugin) => ({ collection: coll(p, plugin), id: p.id, purge: false }),
      output: (r) => ({ row: rowOf(r) }),
    },
    "data.purge": {
      facet: "rookery.data",
      method: "delete",
      input: (p, plugin) => ({ collection: coll(p, plugin), id: p.id, purge: true }),
      output: () => ({}),
    },
    "data.restore": {
      facet: "rookery.data",
      method: "restore",
      input: (p, plugin) => ({ collection: coll(p, plugin), id: p.id }),
      output: (r) => ({ row: rowOf(r) }),
    },
  }
}

function secretKey(p: P, plugin: string) {
  return { namespace: plugin, name: String(p.name), scope: p.scope === "user" ? "user" : "global" }
}

function leaseOut(l: any) {
  return {
    fence: Number(l.fence),
    expiresAt: l.expiresAt instanceof Date ? l.expiresAt.toISOString() : l.expiresAt,
  }
}

function jobOut(j: any) {
  return {
    id: j.id,
    kind: j.kind,
    state: j.state,
    attempt: Number(j.attempt ?? 0),
    result: j.result === undefined ? null : fromValue(j.result),
    params: j.params ? fromValueMap(j.params) : {},
  }
}

/** The facets a method family would use once it is served, for the UNAVAILABLE message. */
const LATER: Record<string, string> = {
  data: "rookery.data (aggregate, batch, import, history, live)",
  spaces: "rookery.spaces",
  entities: "rookery.entities",
  documents: "rookery.documents",
  blobs: "rookery.blobs",
  connections: "rookery.connections",
  schedules: "rookery.schedules",
  sql: "rookery.data Sql",
  users: "rookery.users",
}

/** Calls the platform for a plugin's method, with the token that names the plugin and the person. */
export async function bridge(session: Session, plugin: string, token: string, method: string, params: P) {
  const r = ROUTES[method]
  if (!r) {
    const family = method.split(".")[0] ?? method
    const facet = LATER[family]
    throw new RookeryError(
      "UNAVAILABLE",
      facet
        ? `${method} is not bridged to ${facet} in this version of the extension host`
        : `${method} is not available to host halves in this version of Rookery`,
    )
  }
  try {
    const out = await session.call(r.facet, r.method, r.input(params, plugin), {
      metadata: { [TOKEN]: token },
      timeoutMs: 30_000,
    })
    return r.output ? r.output(out, params) : out
  } catch (e) {
    throw fromSparrow(e)
  }
}

/** A Sparrow error as the SDK's RookeryError. */
export function fromSparrow(e: unknown): RookeryError {
  if (e instanceof RookeryError) return e
  if (e instanceof SparrowError) {
    const code: Record<string, string> = {
      not_found: "NOT_FOUND",
      permission_denied: "FORBIDDEN",
      unauthenticated: "UNAUTHENTICATED",
      invalid_argument: "INVALID",
      already_exists: "CONFLICT",
      aborted: "CONFLICT",
      failed_precondition: "CONFLICT",
      unavailable: "UNAVAILABLE",
      deadline_exceeded: "TIMEOUT",
      unimplemented: "UNAVAILABLE",
      resource_exhausted: "UNAVAILABLE",
    }
    return new RookeryError((code[e.code] ?? "INTERNAL") as any, e.rawMessage || e.message)
  }
  return RookeryError.from(e)
}

/** A RookeryError as a Sparrow error, to answer a call with. */
export function toSparrow(e: unknown): SparrowError {
  if (e instanceof SparrowError) return e
  const r = RookeryError.from(e)
  const status: Record<string, string> = {
    NOT_FOUND: "not_found",
    FORBIDDEN: "permission_denied",
    UNAUTHENTICATED: "unauthenticated",
    INVALID: "invalid_argument",
    CONFLICT: "aborted",
    UNAVAILABLE: "unavailable",
    TIMEOUT: "deadline_exceeded",
  }
  return new SparrowError(status[r.code] ?? "internal", r.message)
}
