// The core library's Value (a union, like JSON with bytes, times and ids) and plain JS values, both ways.

/** A Value as the codec gives it: { variant, value }. */
export interface Value {
  variant: string
  value?: unknown
}

/** A plain JS value from a Value. */
export function fromValue(v: Value | undefined | null): unknown {
  if (!v) return undefined
  switch (v.variant) {
    case "null":
      return null
    case "list":
      return ((v.value as Value[]) ?? []).map(fromValue)
    case "map":
      return fromValueMap(v.value as Record<string, Value>)
    default:
      return v.value
  }
}

/** Plain values from a ValueMap. */
export function fromValueMap(m: Record<string, Value> | undefined): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(m ?? {})) out[k] = fromValue(v)
  return out
}

/** A Value from a plain JS value. Integers are int, other numbers float. */
export function toValue(x: unknown): Value {
  if (x === null || x === undefined) return { variant: "null", value: null }
  if (typeof x === "boolean") return { variant: "bool", value: x }
  if (typeof x === "bigint") return { variant: "int", value: x }
  if (typeof x === "number") return Number.isInteger(x) ? { variant: "int", value: x } : { variant: "float", value: x }
  if (typeof x === "string") return { variant: "text", value: x }
  if (x instanceof Date) return { variant: "time", value: x }
  if (x instanceof Uint8Array) return { variant: "bytes", value: x }
  if (Array.isArray(x)) return { variant: "list", value: x.map(toValue) }
  if (typeof x === "object") return { variant: "map", value: toValueMap(x as Record<string, unknown>) }
  return { variant: "text", value: String(x) }
}

/** A ValueMap from plain values; undefined entries are left out. */
export function toValueMap(m: Record<string, unknown>): Record<string, Value> {
  const out: Record<string, Value> = {}
  for (const [k, v] of Object.entries(m)) if (v !== undefined) out[k] = toValue(v)
  return out
}

/** A short text for any plain value. */
export function show(x: unknown): string {
  if (x === null || x === undefined) return ""
  if (x instanceof Date) return x.toISOString()
  if (x instanceof Uint8Array) return `${x.length} bytes`
  if (typeof x === "object") return JSON.stringify(x)
  return String(x)
}
