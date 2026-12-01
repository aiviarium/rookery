// SchemaForm: every form the console draws from a Sparrow struct type. The fields are the kit's, from fieldsFor
// over the type's rookery.ui.* annotations (schema.ts), and the kit's Form draws them; this adds what Rookery's
// forms hold beyond the kit's: numbers and sizes sent as text. What it gives back is the struct's value.

import { Form } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { untrack } from "solid-js"
import { type FormSchema, startValues, structValue } from "../schema"

export interface SchemaFormProps {
  schema: FormSchema
  /** The value to start from; each field without one starts at its default. */
  value?: Record<string, unknown>
  /** Each change, as the struct's value. */
  onChange?: (value: Record<string, unknown>) => void
  /** Without it, the form has no button of its own: a page that saves more than one form saves it. */
  onSubmit?: (value: Record<string, unknown>) => void | Promise<void>
  submit?: string
  /** Problems by field name, such as a check's. */
  problems?: Record<string, string>
  /** More buttons beside the submit one. */
  actions?: JSX.Element
}

export function SchemaForm(p: SchemaFormProps) {
  const start = untrack(() => startValues(p.schema, p.value))
  // The page holds the value from the start, as it would after a change.
  untrack(() => p.onChange?.(structValue(p.schema, start)))
  return (
    <Form
      fields={p.schema.fields}
      value={start}
      problems={p.problems}
      submit={p.submit}
      actions={p.actions}
      onChange={(v) => p.onChange?.(structValue(p.schema, v))}
      onSubmit={p.onSubmit ? (v) => p.onSubmit?.(structValue(p.schema, v)) : undefined}
    />
  )
}
