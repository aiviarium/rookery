// A plugin's collections over rookery.data, with plain values: a row is its system fields and its
// values as one object, and a filter is an object of fields and operators (FILTER.md).
//
//   const row = await rk.data.notes.insert({ text: "hi" })
//   const page = await ctx.data.notes.find({ where: { text: { ne: "" } }, orderBy: ["-createdAt"] })
import type { Api, CallOptions } from "./api"
import type { data } from "./generated"
import { fromValueMap, toValue, toValueMap } from "./value"

/** The fields every row has, beside its own. */
export interface SystemFields {
  id: string
  rev: number
  space?: string
  user?: string
  seq?: number
  createdAt: Date
  createdBy: string
  updatedAt?: Date
  updatedBy?: string
  deletedAt?: Date
}

export type Row = SystemFields & Record<string, unknown>

/** Operators on a field's value; several are combined with AND. */
export interface Condition {
  eq?: unknown
  ne?: unknown
  in?: unknown[]
  nin?: unknown[]
  lt?: unknown
  lte?: unknown
  gt?: unknown
  gte?: unknown
  contains?: unknown[]
}

/**
 * A filter: each field equals a value, or meets a Condition; and, or and not combine filters. A
 * field that is a plain object is a Condition.
 */
export type Where = { and?: Where[]; or?: Where[]; not?: Where } & {
  [field: string]: unknown
}

export interface Query {
  where?: Where
  search?: string
  /** Fields to order by, "-field" for descending. */
  orderBy?: string[]
  select?: string[]
  include?: string[]
  spaces?: string[]
  trashed?: boolean
  limit?: number
  /** The next of the page before. */
  after?: Uint8Array
}

export interface Page {
  rows: Row[]
  /** The rows include fields point at, by collection: namespace/name. */
  included: Array<{ collection: string; row: Row }>
  /** Where the next page starts, when there is one. */
  next?: Uint8Array
}

export interface Collection {
  find(query?: Query, opts?: CallOptions): Promise<Page>
  /** Every row that matches, page after page. */
  scan(query?: Omit<Query, "after">, opts?: CallOptions): AsyncIterable<Row>
  count(query?: Pick<Query, "where" | "search" | "spaces" | "trashed">, opts?: CallOptions): Promise<number>
  get(id: string, opts?: { trashed?: boolean } & CallOptions): Promise<Row | null>
  insert(
    values: Record<string, unknown>,
    opts?: { space?: string; idempotencyKey?: string } & CallOptions,
  ): Promise<Row>
  update(
    id: string,
    patch: Record<string, unknown>,
    opts?: { ifRev?: number; idempotencyKey?: string } & CallOptions,
  ): Promise<Row>
  upsert(values: Record<string, unknown>, on: string[], opts?: { space?: string } & CallOptions): Promise<Row>
  /** To the trash when the collection has one; for good with purge. */
  delete(id: string, opts?: { ifRev?: number; purge?: boolean } & CallOptions): Promise<Row>
  restore(id: string, opts?: CallOptions): Promise<Row>
}

/** Collections by name, in a namespace: rk.data.notes, or rk.data.collection("notes"). */
export type Data = { collection(name: string, namespace?: string): Collection } & {
  readonly [name: string]: Collection
}

/** A row as plain values. */
export function rowOf(r: data.Row): Row {
  const out: Record<string, unknown> = { ...fromValueMap(r.values) }
  for (const k of [
    "id",
    "rev",
    "space",
    "user",
    "seq",
    "createdAt",
    "createdBy",
    "updatedAt",
    "updatedBy",
    "deletedAt",
  ] as const)
    if (r[k] !== undefined) out[k] = r[k]
  return out as Row
}

/** A filter as rookery.data's Where. */
export function whereOf(w: Where): data.Where {
  const all: data.Where[] = []
  for (const [k, v] of Object.entries(w)) {
    if (v === undefined) continue
    if (k === "and" || k === "or") {
      all.push({ variant: k, value: (v as Where[]).map(whereOf) })
    } else if (k === "not") {
      all.push({ variant: "not", value: whereOf(v as Where) })
    } else {
      all.push({ variant: "field", value: { field: k, condition: conditionOf(v) } })
    }
  }
  return all.length === 1 ? all[0]! : { variant: "and", value: all }
}

function conditionOf(v: unknown): data.Condition {
  const plain =
    v !== null &&
    typeof v === "object" &&
    !Array.isArray(v) &&
    !(v instanceof Date) &&
    !(v instanceof Uint8Array)
  if (!plain) return { eq: toValue(v) }
  const c: data.Condition = {}
  for (const [op, x] of Object.entries(v as Condition)) {
    if (x === undefined) continue
    switch (op) {
      case "in":
      case "nin":
      case "contains":
        c[op] = (x as unknown[]).map(toValue)
        break
      case "eq":
      case "ne":
      case "lt":
      case "lte":
      case "gt":
      case "gte":
        c[op] = toValue(x)
        break
      default:
        throw new TypeError(`${op} is not a filter operator`)
    }
  }
  return c
}

const orderOf = (s: string): data.Order =>
  s.startsWith("-") ? { field: s.slice(1), descending: true } : { field: s, descending: false }

/** The collections of a namespace through api.data. */
export function makeData(api: Api, namespace: string): Data {
  const cache = new Map<string, Collection>()
  const collection = (name: string, ns = namespace): Collection => {
    const key = `${ns}/${name}`
    let c = cache.get(key)
    if (!c) {
      c = makeCollection(api, { namespace: ns, name })
      cache.set(key, c)
    }
    return c
  }
  return new Proxy({ collection } as Data, {
    get: (target, p) =>
      p === "collection" ? target.collection : typeof p === "string" ? collection(p) : undefined,
  })
}

function makeCollection(api: Api, ref: data.CollectionRef): Collection {
  const query = (q: Query = {}): data.Query => ({
    collection: ref,
    spaces: q.spaces ?? [],
    ...(q.where ? { where: whereOf(q.where) } : {}),
    ...(q.search ? { search: q.search } : {}),
    orderBy: (q.orderBy ?? []).map(orderOf),
    select: q.select ?? [],
    include: q.include ?? [],
    trashed: q.trashed ?? false,
    ...(q.limit !== undefined ? { limit: q.limit } : {}),
    ...(q.after !== undefined ? { after: q.after } : {}),
  })
  const c: Collection = {
    async find(q, opts) {
      const p = await api.data.find(query(q), opts)
      return {
        rows: p.rows.map(rowOf),
        included: p.included.map((i) => ({
          collection: `${i.collection.namespace}/${i.collection.name}`,
          row: rowOf(i.row),
        })),
        ...(p.next !== undefined ? { next: p.next } : {}),
      }
    },
    async *scan(q, opts) {
      let after: Uint8Array | undefined
      for (;;) {
        const p = await c.find({ ...q, ...(after !== undefined ? { after } : {}) }, opts)
        yield* p.rows
        if (p.next === undefined || p.rows.length === 0) return
        after = p.next
      }
    },
    count: (q = {}, opts) =>
      api.data.count(
        {
          collection: ref,
          spaces: q.spaces ?? [],
          ...(q.where ? { where: whereOf(q.where) } : {}),
          ...(q.search ? { search: q.search } : {}),
          trashed: q.trashed ?? false,
        },
        opts,
      ),
    async get(id, opts) {
      const rows = await api.data.get({ collection: ref, ids: [id], trashed: opts?.trashed ?? false }, opts)
      return rows[0] ? rowOf(rows[0]) : null
    },
    insert: async (values, opts) =>
      rowOf(
        await api.data.insert(
          {
            collection: ref,
            values: toValueMap(values),
            ...(opts?.space ? { space: opts.space } : {}),
            ...(opts?.idempotencyKey ? { idempotencyKey: opts.idempotencyKey } : {}),
          },
          opts,
        ),
      ),
    update: async (id, patch, opts) =>
      rowOf(
        await api.data.update(
          {
            collection: ref,
            id,
            patch: toValueMap(patch),
            ops: [],
            ...(opts?.ifRev !== undefined ? { ifRev: opts.ifRev } : {}),
            ...(opts?.idempotencyKey ? { idempotencyKey: opts.idempotencyKey } : {}),
          },
          opts,
        ),
      ),
    upsert: async (values, on, opts) =>
      rowOf(
        await api.data.upsert(
          { collection: ref, on, values: toValueMap(values), ...(opts?.space ? { space: opts.space } : {}) },
          opts,
        ),
      ),
    delete: async (id, opts) =>
      rowOf(
        await api.data.delete(
          {
            collection: ref,
            id,
            purge: opts?.purge ?? false,
            ...(opts?.ifRev !== undefined ? { ifRev: opts.ifRev } : {}),
          },
          opts,
        ),
      ),
    restore: async (id, opts) => rowOf(await api.data.restore({ collection: ref, id }, opts)),
  }
  return c
}
