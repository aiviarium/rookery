// Forms from Sparrow struct types. A plugin's types carry rookery.ui.* annotations (label, help, default, secret,
// choices, group); the UI kit's fieldsFor reads ui.*, so the annotations are renamed onto a copy of the facet and
// fieldsFor makes the fields. What fieldsFor has no word for (default, choices, group) is added here.

import { schema } from "@aiviarium/sparrow"
import { type FieldSpec, fieldsFor } from "@aiviarium/sparrow-client/ui"

export type Facet = schema.Facet

/** A Sparrow facet document, as a definition stores one (a feature's facet, a plugin's types). */
export function decodeFacet(b: Uint8Array): Facet {
  return schema.decodeFacet(b)
}

/** A form's field: the kit's FieldSpec and the group it is drawn under. */
export type SchemaField = FieldSpec & {
  group?: string
  /** A method of the same facet whose output lines are the field's choices, once the feature is applied. */
  choicesFrom?: string
}

/** What a form needs from a struct type. */
export interface FormSchema {
  fields: SchemaField[]
  /** Each field's rookery.ui.default. */
  defaults: Record<string, unknown>
}

const PREFIX = "rookery.ui."

/** rookery.ui.x as ui.x, keeping the rest. */
function renamed(a: schema.Annotations): schema.Annotations {
  const out: schema.Annotations = { ...a }
  for (const [k, v] of Object.entries(a)) if (k.startsWith(PREFIX)) out[`ui.${k.slice(PREFIX.length)}`] = v
  return out
}

/** The facet with every rookery.ui.* annotation of struct fields also under ui.*. */
function forKit(f: Facet): Facet {
  return {
    ...f,
    types: f.types.map((t) =>
      t.kind === "struct" ? { ...t, fields: t.fields.map((x) => ({ ...x, annotations: renamed(x.annotations) })) } : t,
    ),
  }
}

/** The struct a type names, through aliases. */
function structOf(f: Facet, type: string | number): schema.StructDef | undefined {
  let def = f.types.find((d) => d.name === type || d.id === type)
  for (let i = 0; def?.kind === "alias" && i < 16; i++) {
    const target = def.target
    def = typeof target === "number" ? f.types.find((d) => d.id === target) : undefined
  }
  return def?.kind === "struct" ? def : undefined
}

/** The form of a struct type of a facet. Throws when it is no struct. */
export function formOf(f: Facet, type: string | number): FormSchema {
  const fields: SchemaField[] = fieldsFor(forKit(f), type)
  const def = structOf(f, type)
  const defaults: Record<string, unknown> = {}
  for (const spec of fields) {
    const a = def?.fields.find((x) => x.name === spec.key)?.annotations ?? {}
    const d = a[`${PREFIX}default`]
    if (d !== undefined) defaults[spec.key] = d
    const choices = a[`${PREFIX}choices`]
    // A list is a fixed set; a name is a method of the applied feature, so until then the field is free text.
    if (Array.isArray(choices) && choices.length) {
      spec.kind = "enum"
      spec.options = choices.map((c) => ({ value: String(c) }))
    } else if (typeof choices === "string" && choices) spec.choicesFrom = choices
    const g = a[`${PREFIX}group`]
    if (typeof g === "string" && g) spec.group = g
    // A field with a default needs nothing typed: the default is there to start from.
    if (d !== undefined && spec.kind === "secret") spec.required = false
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

/** The fields by group, ungrouped first, each group in the order its first field comes. */
export function grouped(fields: readonly SchemaField[]): { group?: string; fields: SchemaField[] }[] {
  const out: { group?: string; fields: SchemaField[] }[] = []
  for (const f of fields) {
    let g = out.find((x) => x.group === f.group)
    if (!g) {
      g = { group: f.group, fields: [] }
      if (f.group === undefined) out.unshift(g)
      else out.push(g)
    }
    g.fields.push(f)
  }
  return out
}

const blank = (v: unknown) => v === undefined || v === null || v === ""

/** The form's starting values: the defaults under what is already set. */
export function startValues(s: FormSchema, current: Record<string, unknown> = {}): Record<string, unknown> {
  const out: Record<string, unknown> = { ...s.defaults }
  for (const [k, v] of Object.entries(current)) if (v !== undefined) out[k] = v
  return out
}

/** The struct value to send: blank fields that are not required left out, empty lists kept. */
export function structValue(s: FormSchema, v: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const f of s.fields) {
    const x = v[f.key]
    if (blank(x)) {
      if (f.kind === "boolean") out[f.key] = false
      else if (f.required && f.kind === "text") out[f.key] = ""
      continue
    }
    out[f.key] = x
  }
  return out
}

/** Problems by field from Sparrow Problems whose path, after prefix, starts with the field's name. */
export function problemsAt(
  problems: readonly { path: string[]; message: string }[],
  prefix: readonly string[],
): { byField: Record<string, string>; other: string[] } {
  const byField: Record<string, string> = {}
  const other: string[] = []
  for (const p of problems) {
    const at = prefix.every((x, i) => p.path[i] === x) ? p.path.slice(prefix.length) : undefined
    if (at?.[0] && byField[at[0]] === undefined) byField[at[0]] = p.message
    else if (at) other.push(p.message)
  }
  return { byField, other }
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
