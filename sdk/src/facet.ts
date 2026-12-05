// The types of a plugin's own facets. A server half declares its methods with them:
//
//   rk.facet("", (f) => {
//     f.method("greet", { input: t.struct({ name: t.string }), output: t.string }, (ctx, { name }) => `Hello, ${name}`)
//   })
//
// The TypeScript type of a handler's input and output follows from them, and the SDK compiles them to
// the Sparrow facet the host publishes: the plugin's types from ID 128, and the core library's Value,
// ValueMap and ErrorDetail at their own IDs. t.value is any plain value (JSON with bytes and times),
// carried as the core Value.
import { schema } from "@aiviarium/sparrow"
import { descriptors } from "./generated"
import { fromValue, toValue } from "./value"

/** Sparrow annotations by key, such as rookery.ui.label: on a struct field, they go on the field. */
export type Annotations = Record<string, unknown>

/** A type's description, as the compiler and the value conversion read it. */
export type Desc = (
  | { kind: "unit" | "bool" | "int" | "uint" | "float" | "string" | "bytes" | "time" | "uuid" | "value" }
  | { kind: "list" | "map" | "optional" | "removed"; of: Desc }
  | { kind: "struct"; name?: string; doc?: string; fields: Record<string, Desc> }
  | { kind: "enum"; name?: string; doc?: string; values: string[] }
  | { kind: "union"; name?: string; doc?: string; variants: Record<string, Desc> }
) & { ann?: Annotations }

/** A type of a plugin's facet; T is how JavaScript holds its values. */
export interface Type<T> {
  readonly desc: Desc
  /** Never set: it carries T for the type checker. */
  readonly __type?: T
}

/** A struct field that may be left out. */
export interface Optional<T> extends Type<T | null> {
  readonly optional: true
}

/** A removed struct field, kept as a Sparrow tombstone so its tag stays reserved. */
export interface Removed<T> extends Type<T | null> {
  readonly removed: true
}

export type Infer<X> = X extends Type<infer T> ? T : never

type Fields = Record<string, Type<unknown>>
type RemovedKeys<F extends Fields> = { [K in keyof F]: F[K] extends Removed<unknown> ? K : never }[keyof F]
type OptionalKeys<F extends Fields> = {
  [K in keyof F]: F[K] extends Removed<unknown> ? never : F[K] extends Optional<unknown> ? K : never
}[keyof F]
type Flat<O> = { [K in keyof O]: O[K] }
export type StructOf<F extends Fields> = Flat<
  { [K in Exclude<keyof F, OptionalKeys<F> | RemovedKeys<F>>]: Infer<F[K]> } & {
    [K in OptionalKeys<F>]?: Infer<F[K]>
  }
>
export type UnionOf<V extends Fields> = {
  [K in Exclude<keyof V, RemovedKeys<V>>]: { variant: K; value: Infer<V[K]> }
}[Exclude<keyof V, RemovedKeys<V>>]

interface Named {
  /** The type's name in the facet. Without one it is named after where it is used. */
  name?: string
  doc?: string
}

const prim = <T>(
  kind: "unit" | "bool" | "int" | "uint" | "float" | "string" | "bytes" | "time" | "uuid" | "value",
) => Object.freeze({ desc: Object.freeze({ kind }) }) as Type<T>

export const t = {
  unit: prim<null>("unit"),
  bool: prim<boolean>("bool"),
  /** A signed integer, at most 2^53 in magnitude here. */
  int: prim<number>("int"),
  uint: prim<number>("uint"),
  float: prim<number>("float"),
  string: prim<string>("string"),
  bytes: prim<Uint8Array>("bytes"),
  time: prim<Date>("time"),
  uuid: prim<string>("uuid"),
  /** Any plain value: null, a boolean, number, string, Uint8Array, Date, array or object of them. */
  value: prim<unknown>("value"),
  list: <T>(of: Type<T>): Type<T[]> => ({ desc: { kind: "list", of: of.desc } }),
  /** Values by string key. */
  map: <T>(of: Type<T>): Type<Record<string, T>> => ({ desc: { kind: "map", of: of.desc } }),
  /** A value or null; as a struct field, one that may be left out. */
  optional: <T>(of: Type<T>): Optional<T> => ({ desc: { kind: "optional", of: of.desc }, optional: true }),
  /** A removed struct field, kept as a Sparrow tombstone so its tag and later tags stay stable. */
  removed: <T>(of: Type<T>): Removed<T> => ({ desc: { kind: "removed", of: of.desc }, removed: true }),
  struct: <F extends Fields>(fields: F, opts: Named = {}): Type<StructOf<F>> => ({
    desc: {
      kind: "struct",
      ...opts,
      fields: Object.fromEntries(Object.entries(fields).map(([k, v]) => [k, v.desc])),
    },
  }),
  enum: <const V extends string>(values: readonly V[], opts: Named = {}): Type<V> => ({
    desc: { kind: "enum", ...opts, values: [...values] },
  }),
  /** One of several variants, held as { variant, value }. */
  union: <V extends Fields>(variants: V, opts: Named = {}): Type<UnionOf<V>> => ({
    desc: {
      kind: "union",
      ...opts,
      variants: Object.fromEntries(Object.entries(variants).map(([k, v]) => [k, v.desc])),
    },
  }),
}

/** The type with annotations added, which a struct field of it carries. */
export function annotate<X extends Type<unknown>>(type: X, ann: Annotations): X {
  return { ...type, desc: { ...type.desc, ann: { ...type.desc.ann, ...ann } } }
}

/** Who may call a method: those who use the plugin, or only those who manage rookery.*. */
export type Level = "use" | "manage"

/** One method of a facet, as the compiler takes it. */
export interface MethodDesc {
  name: string
  input: Desc
  output: Desc
  stream: boolean
  /** The output is a byte stream, such as a terminal's; output is then unit. */
  bytes?: boolean
  level: Level
  doc?: string
  idempotent?: boolean
  annotations?: Annotations
}

const VALUE = 79
const VALUE_MAP = 80
const ERROR_DETAIL = 82
const FIRST_OWN = 128

let core: { types: schema.TypeDef[]; sigils: schema.Sigil[] } | undefined

/** The core library's types a plugin facet carries: Value, ValueMap and ErrorDetail's closure. */
function coreDefs() {
  if (core) return core
  const b64 = descriptors["rookery.ext"].facet!
  const ext = schema.decodeFacet(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)))
  const byId = new Map(ext.types.map((t) => [t.id, t]))
  const types = new Map<number, schema.TypeDef>()
  const sigils = new Set<number>()
  const visit = (r: schema.TypeRef) => {
    if (typeof r !== "number") {
      for (const x of r.slice(1) as schema.TypeRef[]) visit(x)
      return
    }
    const td = byId.get(r)
    if (!td || types.has(r)) return
    types.set(r, td)
    if (td.kind === "struct") for (const f of td.fields) visit(f.type)
    else if (td.kind === "union") for (const f of td.variants) visit(f.type)
    else if (td.kind === "alias") visit(td.target)
    else for (const v of td.values) sigils.add(v)
  }
  for (const id of [VALUE, VALUE_MAP, ERROR_DETAIL]) visit(id)
  core = { types: [...types.values()], sigils: ext.sigils.filter((s) => sigils.has(s.id)) }
  return core
}

const pascal = (s: string) =>
  s
    .split(/[^A-Za-z0-9]+/)
    .filter(Boolean)
    .map((w) => w[0]!.toUpperCase() + w.slice(1))
    .join("")

/**
 * The Sparrow facet of a plugin's methods, with facet ID 0: the host gives it its ID. Every method
 * is in one service.
 */
export function compileFacet(
  name: string,
  version: string,
  service: string,
  methods: MethodDesc[],
  /** Named types the facet holds besides those its methods reach, such as a feature's Config. */
  extra: Record<string, Desc> = {},
): schema.Facet {
  const { types: coreTypes, sigils: coreSigils } = coreDefs()
  const types: schema.TypeDef[] = coreTypes.map(schema.cloneTypeDef)
  const sigils: schema.Sigil[] = coreSigils.map((s) => ({ ...s, annotations: { ...s.annotations } }))
  const ids = new Map<Desc, number>()
  const names = new Map<string, Desc>()
  for (const td of types) names.set(td.name, td as unknown as Desc)
  let nextType = FIRST_OWN
  let nextSigil = FIRST_OWN
  const ann = (doc?: string): schema.Annotations => (doc ? { doc } : {})

  const named = (d: Desc & { name?: string }, hint: string): number => {
    const known = ids.get(d)
    if (known !== undefined) return known
    const n = d.name ?? hint
    if (!/^[A-Za-z][A-Za-z0-9]*$/.test(n)) throw new TypeError(`${JSON.stringify(n)} is not a type name`)
    if (names.has(n)) throw new TypeError(`facet ${name}: two types are named ${n}; name one with { name }`)
    names.set(n, d)
    const id = nextType++
    ids.set(d, id)
    return id
  }

  const ref = (d: Desc, hint: string): schema.TypeRef => {
    switch (d.kind) {
      case "unit":
        return schema.T.unit
      case "bool":
        return schema.T.bool
      case "int":
        return schema.T.int
      case "uint":
        return schema.T.uint
      case "float":
        return schema.T.float64
      case "string":
        return schema.T.string
      case "bytes":
        return schema.T.bytes
      case "time":
        return schema.T.timestamp
      case "uuid":
        return schema.T.uuid
      case "value":
        return VALUE
      case "list":
        return [0, ref(d.of, `${hint}Item`)]
      case "map":
        return [1, schema.T.string, ref(d.of, `${hint}Value`)]
      case "optional":
        return [2, ref(d.of, hint)]
      case "removed":
        throw new TypeError(`facet ${name}: t.removed is only allowed as a struct field or union variant`)
      case "struct": {
        const known = ids.get(d)
        if (known !== undefined) return known
        const id = named(d, hint)
        const tn = d.name ?? hint
        const fields = Object.entries(d.fields).map(([fname, fd], tag) => {
          const rem = fd.kind === "removed"
          const base = rem ? fd.of : fd
          const opt = rem || base.kind === "optional"
          const target = base.kind === "optional" ? base.of : base
          return {
            tag,
            name: fname,
            type: ref(target, `${tn}${pascal(fname)}`),
            flags: (opt ? schema.FieldFlags.optional : 0) | (rem ? schema.FieldFlags.removed : 0),
            annotations: { ...target.ann, ...base.ann, ...fd.ann },
          }
        })
        types.push({ kind: "struct", id, name: tn, fields, flags: 0, annotations: ann(d.doc) })
        return id
      }
      case "union": {
        const known = ids.get(d)
        if (known !== undefined) return known
        const id = named(d, hint)
        const tn = d.name ?? hint
        const variants = Object.entries(d.variants).map(([vname, vd], tag) => {
          const rem = vd.kind === "removed"
          if (vd.kind === "optional" || (rem && vd.of.kind === "optional")) {
            throw new TypeError(`facet ${name}: union ${tn} variant ${vname} cannot be optional`)
          }
          const target = rem ? vd.of : vd
          return {
            tag,
            name: vname,
            type: ref(target, `${tn}${pascal(vname)}`),
            flags: rem ? schema.FieldFlags.removed : 0,
            annotations: { ...(rem ? vd.of.ann : undefined), ...vd.ann },
          }
        })
        types.push({ kind: "union", id, name: tn, variants, annotations: ann(d.doc) })
        return id
      }
      case "enum": {
        const known = ids.get(d)
        if (known !== undefined) return known
        const id = named(d, hint)
        const tn = d.name ?? hint
        const values = d.values.map((v) => {
          const sid = nextSigil++
          sigils.push({ id: sid, name: `${tn}.${v}`, kind: schema.SigilKind.enumValue, annotations: {} })
          return sid
        })
        types.push({ kind: "enum", id, name: tn, values, annotations: ann(d.doc) })
        return id
      }
    }
  }

  for (const [hint, d] of Object.entries(extra)) ref(d, hint)
  const ms: schema.Method[] = []
  const seen = new Set<string>()
  for (const [i, m] of methods.entries()) {
    if (!/^[a-z][A-Za-z0-9]*$/.test(m.name))
      throw new TypeError(`facet ${name}: ${JSON.stringify(m.name)} is not a method name (lowerCamelCase)`)
    if (seen.has(m.name)) throw new TypeError(`facet ${name}: method ${m.name} is declared twice`)
    seen.add(m.name)
    const base = pascal(m.name)
    const input = ref(m.input, `${base}Input`)
    const output = ref(m.output, `${base}Output`)
    const annotations: schema.Annotations = { "sparrow.level": m.level, ...ann(m.doc), ...m.annotations }
    ms.push({
      id: i,
      name: m.name,
      input,
      output: m.bytes ? schema.byteStream() : m.stream ? [3, output] : output,
      errors: [],
      flags: m.idempotent ? schema.MethodFlags.idempotent : 0,
      annotations,
    })
  }
  const f: schema.Facet = {
    id: 0,
    name,
    version,
    types,
    services: ms.length ? [{ id: 0, name: service, methods: ms, annotations: {} }] : [],
    sigils,
    implements: null,
    retired: [],
    annotations: {},
  }
  const index = schema.typeIndex(f.types)
  for (const m of ms) {
    if (schema.needsEnd(m.input, index)) m.flags |= schema.MethodFlags.inputEnds
    if (schema.needsEnd(m.output, index)) m.flags |= schema.MethodFlags.outputEnds
  }
  const c = schema.canonicalFacet(f)
  schema.validateFacet({ ...c, id: 16 })
  return c
}

/** A value as the Sparrow codec decoded it, as the handler takes it: Values become plain values. */
export function fromWire(d: Desc, v: unknown): unknown {
  if (v === null || v === undefined) return v ?? null
  switch (d.kind) {
    case "value":
      return fromValue(v)
    case "int":
    case "uint":
      return typeof v === "bigint" && Number.isSafeInteger(Number(v)) ? Number(v) : v
    case "list":
      return (v as unknown[]).map((x) => fromWire(d.of, x))
    case "map":
      return Object.fromEntries(entries(v).map(([k, x]) => [k, fromWire(d.of, x)]))
    case "optional":
      return fromWire(d.of, v)
    case "struct": {
      const out: Record<string, unknown> = {}
      for (const [k, x] of entries(v)) {
        const fd = d.fields[k]
        if (fd && fd.kind !== "removed") out[k] = fromWire(fd, x)
      }
      return out
    }
    case "removed":
      return null
    case "union": {
      const u = v as { variant: string; value: unknown }
      const vd = d.variants[u.variant]
      return vd && vd.kind !== "removed" ? { variant: u.variant, value: fromWire(vd, u.value) } : u
    }
  }
  return v
}

/** A handler's value as the Sparrow codec encodes it: plain values become Values. */
export function toWire(d: Desc, v: unknown): unknown {
  switch (d.kind) {
    case "value":
      return toValue(v)
    case "unit":
      return null
    case "optional":
      return v === null || v === undefined ? null : toWire(d.of, v)
    case "list":
      return (v as unknown[]).map((x) => toWire(d.of, x))
    case "map":
      return Object.fromEntries(entries(v).map(([k, x]) => [k, toWire(d.of, x)]))
    case "struct": {
      if (v === null || typeof v !== "object") throw new TypeError(`expected an object, not ${String(v)}`)
      const out: Record<string, unknown> = {}
      for (const [k, fd] of Object.entries(d.fields)) {
        if (fd.kind === "removed") continue
        const x = (v as Record<string, unknown>)[k]
        if (fd.kind === "optional") {
          if (x !== undefined && x !== null) out[k] = toWire(fd.of, x)
        } else out[k] = toWire(fd, x)
      }
      return out
    }
    case "removed":
      throw new TypeError("removed fields have no wire value")
    case "union": {
      const u = v as { variant: string; value: unknown }
      const vd = d.variants[u?.variant]
      if (!vd || vd.kind === "removed") throw new TypeError(`no variant ${String(u?.variant)}`)
      return { variant: u.variant, value: toWire(vd, u.value) }
    }
  }
  return v
}

function entries(v: unknown): [string, unknown][] {
  if (v instanceof Map) return [...v].map(([k, x]) => [String(k), x])
  return Object.entries(v as Record<string, unknown>)
}
