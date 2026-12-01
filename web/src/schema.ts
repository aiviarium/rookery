// Forms from Sparrow struct types. A plugin's types carry rookery.ui.* annotations (label, help, default, secret,
// choices, group), which the UI kit's fieldsFor reads through its prefix option. What it has no word for is added
// here: a number or size held as text, and choices that come from a method once the feature is applied.

import { schema } from "@aiviarium/sparrow"
import { type FieldSpec, fieldsFor, startValues as kitStart, structValue as kitStruct } from "@aiviarium/sparrow-client/ui"

export type Facet = schema.Facet

/** A Sparrow facet document, as a definition stores one (a feature's facet, a plugin's types). */
export function decodeFacet(b: Uint8Array): Facet {
  return schema.decodeFacet(b)
}

/** A form's field: the kit's FieldSpec and what Rookery adds to it. */
export type SchemaField = FieldSpec & {
  /** A method of the same facet whose output lines are the field's choices, once the feature is applied. */
  choicesFrom?: string
  /** A number or bytes field whose type is text: the form holds a number, the value sent is its text. */
  asText?: boolean
}

/** What a form needs from a struct type. */
export interface FormSchema {
  fields: SchemaField[]
  /** Each field's rookery.ui.default. */
  defaults: Record<string, unknown>
}

const PREFIX = "rookery.ui."

/** The struct a type names, through aliases. */
function structOf(f: Facet, type: string | number): schema.StructDef | undefined {
  let def = f.types.find((d) => d.name === type || d.id === type)
  for (let i = 0; def?.kind === "alias" && i < 16; i++) {
    const target = def.target
    def = typeof target === "number" ? f.types.find((d) => d.id === target) : undefined
  }
  return def?.kind === "struct" ? def : undefined
}

/** Whether a field's type is text, through optional and aliases. */
function isText(f: Facet, t: schema.TypeRef): boolean {
  for (let i = 0; i < 16; i++) {
    if (Array.isArray(t)) {
      if (t[0] !== 2) return false
      t = t[1]
      continue
    }
    if (t === schema.T.string) return true
    const d = f.types.find((x) => x.id === t)
    if (d?.kind !== "alias" || typeof d.target !== "number") return false
    t = d.target
  }
  return false
}

const SIZE_UNITS: Record<string, number> = {
  kib: 2 ** 10,
  mib: 2 ** 20,
  gib: 2 ** 30,
  tib: 2 ** 40,
  kb: 1e3,
  mb: 1e6,
  gb: 1e9,
  tb: 1e12,
  k: 2 ** 10,
  m: 2 ** 20,
  g: 2 ** 30,
  t: 2 ** 40,
  b: 1,
}

/** "4GiB", "512m" or a number of bytes, as bytes; undefined when it is none of those. */
export function parseSize(s: string): number | undefined {
  const m = /^\s*([0-9]*\.?[0-9]+)\s*([a-z]*)\s*$/i.exec(s)
  if (!m) return undefined
  const mult = m[2] ? SIZE_UNITS[m[2].toLowerCase()] : 1
  return mult === undefined ? undefined : Math.round(Number(m[1]) * mult)
}

/** A text value as the number its field holds, or the text when it reads as none. */
function fromText(spec: SchemaField, v: unknown): unknown {
  if (!spec.asText || typeof v !== "string") return v
  if (v.trim() === "") return undefined
  const n = spec.kind === "bytes" ? parseSize(v) : Number(v)
  return n === undefined || Number.isNaN(n) ? v : n
}

/** The form of a struct type of a facet. Throws when it is no struct. */
export function formOf(f: Facet, type: string | number): FormSchema {
  const fields: SchemaField[] = fieldsFor(f, type, { prefix: PREFIX })
  const def = structOf(f, type)
  const defaults: Record<string, unknown> = {}
  for (const spec of fields) {
    const fd = def?.fields.find((x) => x.name === spec.key)
    if ((spec.kind === "number" || spec.kind === "bytes") && fd && isText(f, fd.type)) spec.asText = true
    spec.default = fromText(spec, spec.default)
    if (spec.default === undefined) delete spec.default
    else defaults[spec.key] = spec.default
    // A list is a fixed set, which fieldsFor makes an enum; a name is a method of the applied feature, so until
    // then the field is free text.
    const choices = fd?.annotations[`${PREFIX}choices`]
    if (typeof choices === "string" && choices) spec.choicesFrom = choices
  }
  return { fields, defaults }
}

/** The form with these fields' choices filled in, as enums: by field name, the values to pick from. */
export function withChoices(s: FormSchema, choices: Record<string, string[]>): FormSchema {
  return {
    ...s,
    fields: s.fields.map((f) => {
      const c = choices[f.key]
      return c?.length ? { ...f, kind: "enum", options: c.map((value) => ({ value })) } : f
    }),
  }
}

/** The form's starting values: the defaults under what is already set, text read as the numbers it holds. */
export function startValues(s: FormSchema, current: Record<string, unknown> = {}): Record<string, unknown> {
  const read: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(current)) {
    const spec = s.fields.find((f) => f.key === k)
    read[k] = spec ? fromText(spec, v) : v
  }
  return kitStart(s.fields, read)
}

/** The struct value to send, as the kit makes it, with numbers held as text sent as text. */
export function structValue(s: FormSchema, v: Record<string, unknown>): Record<string, unknown> {
  const out = kitStruct(s.fields, v)
  for (const f of s.fields) {
    const x = out[f.key]
    if (f.asText && typeof x === "number") out[f.key] = String(x)
    else if (f.asText && f.required && x === undefined) out[f.key] = ""
  }
  return out
}

/** The method a provisioner facet makes machines with; its input's arguments field is the kind's own struct. */
export const CREATE_METHOD = "createMachine"

/** The form of a provisioner facet's create arguments, or undefined when it makes no machines. */
export function createForm(f: Facet | undefined): FormSchema | undefined {
  if (!f) return undefined
  const m = f.services.flatMap((s) => s.methods).find((x) => x.name === CREATE_METHOD)
  const input = m && typeof m.input === "number" ? structOf(f, m.input) : undefined
  const field = input?.fields.find((x) => x.name === "arguments")
  if (!field || typeof field.type !== "number" || !structOf(f, field.type)) return undefined
  return formOf(f, field.type)
}
