// The core library's Value type (interfaces/idl, type 79) as plain JavaScript, both ways. Rookery's
// facets carry run-time values as this union; a plugin's own facets use the same shape for its
// methods' params and results, so a host half and a client half deal in plain JSON-like values.
//
//   JavaScript                Value variant
//   null, undefined           null
//   boolean                   bool
//   integer number, bigint    int
//   other number              float
//   string                    text
//   Uint8Array                bytes
//   Date                      time
//   Array                     list
//   object                    map
//
// Reading, uuid becomes its string form and time an ISO 8601 string, so a value read back is what
// JSON.stringify would keep.

import type { Value, ValueMap } from "./generated"

/** A Value as the Sparrow codec represents a union. */
export interface ValueUnion {
  variant: string | number
  value?: unknown
}

/** A plain value as a Value union. */
export function toValue(v: unknown): Value {
  if (v === null || v === undefined) return { variant: "null", value: null }
  switch (typeof v) {
    case "boolean":
      return { variant: "bool", value: v }
    case "number":
      return Number.isSafeInteger(v) ? { variant: "int", value: v } : { variant: "float", value: v }
    case "bigint":
      return { variant: "int", value: v as unknown as number }
    case "string":
      return { variant: "text", value: v }
  }
  if (v instanceof Uint8Array) return { variant: "bytes", value: v }
  if (v instanceof Date) return { variant: "time", value: v }
  if (Array.isArray(v)) return { variant: "list", value: v.map(toValue) }
  if (typeof v === "object") {
    if (typeof (v as { toJSON?: unknown }).toJSON === "function") return toValue((v as any).toJSON())
    return { variant: "map", value: toValueMap(v as Record<string, unknown>) }
  }
  throw new TypeError(`a ${typeof v} is not a value`)
}

/** A plain object as a ValueMap: undefined members are left out. */
export function toValueMap(m: Record<string, unknown>): ValueMap {
  const out: ValueMap = {}
  for (const [k, x] of Object.entries(m)) if (x !== undefined) out[k] = toValue(x)
  return out
}

/** A Value union as a plain value. */
export function fromValue(u: unknown): unknown {
  if (u === null || u === undefined) return null
  const { variant, value } = u as ValueUnion
  switch (variant) {
    case "null":
      return null
    case "bool":
    case "text":
    case "bytes":
    case "uuid":
      return value
    case "int":
      return typeof value === "bigint" && Number.isSafeInteger(Number(value)) ? Number(value) : value
    case "float":
      return value
    case "time":
      return value instanceof Date ? value.toISOString() : value
    case "list":
      return (value as unknown[]).map(fromValue)
    case "map":
      return fromValueMap(value)
  }
  return null
}

/** A ValueMap as a plain object. */
export function fromValueMap(m: unknown): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  if (m instanceof Map) for (const [k, x] of m) out[String(k)] = fromValue(x)
  else if (m && typeof m === "object") for (const [k, x] of Object.entries(m)) out[k] = fromValue(x)
  return out
}
