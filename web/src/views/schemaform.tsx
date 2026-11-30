// SchemaForm: every form the console draws from a Sparrow struct type. The fields come from the UI
// kit's fieldsFor over the type's rookery.ui.* annotations (schema.ts); the controls and their look are the
// kit's, with a heading per rookery.ui.group. What it gives back is the struct's value.

import { Button, Callout, Control, Field, fieldRuns, titleOf, validate } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createSignal, createUniqueId, For, Show, untrack } from "solid-js"
import { type FormSchema, grouped, startValues, structValue } from "../schema"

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
  let current = untrack(() => startValues(p.schema, p.value))
  const [values, setValues] = createSignal<Record<string, unknown>>(current)
  const [shown, setShown] = createSignal<Record<string, string>>({})
  const [error, setError] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const base = createUniqueId()
  untrack(() => p.onChange?.(structValue(p.schema, current)))
  const problems = () => ({ ...(p.problems ?? {}), ...shown() })
  const change = (key: string, v: unknown) => {
    current = { ...current, [key]: v }
    setValues(() => current)
    const { [key]: _gone, ...rest } = shown()
    setShown(rest)
    p.onChange?.(structValue(p.schema, current))
  }
  const submit = async (ev: SubmitEvent) => {
    ev.preventDefault()
    if (busy() || !p.onSubmit) return
    const found = validate(p.schema.fields, current)
    setShown(found)
    if (Object.keys(found).length > 0) return
    setError("")
    setBusy(true)
    try {
      await p.onSubmit(structValue(p.schema, current))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <form class="sp-form" novalidate onSubmit={(ev) => void submit(ev)}>
      <For each={grouped(p.schema.fields)}>
        {(g) => (
          <>
            <Show when={g.group}>
              <h4 class="sp-section__title">{g.group}</h4>
            </Show>
            <For each={fieldRuns(g.fields)}>
              {(run) => {
                const fields = () => (
                  <For each={run.fields}>
                    {(f) => (
                      <Field
                        inline={run.switches}
                        label={titleOf(f)}
                        help={f.help}
                        error={problems()[f.key]}
                        required={f.required}
                        for={`${base}-${f.key}`}
                      >
                        <Control
                          id={`${base}-${f.key}`}
                          spec={f}
                          value={values()[f.key]}
                          invalid={!!problems()[f.key]}
                          onChange={(v) => change(f.key, v)}
                        />
                      </Field>
                    )}
                  </For>
                )
                return run.switches ? <div class="sp-switches">{fields()}</div> : fields()
              }}
            </For>
          </>
        )}
      </For>
      <Show when={!p.schema.fields.length}>
        <div class="sp-muted">It takes nothing.</div>
      </Show>
      <Show when={error()}>
        <Callout tone="danger">{error()}</Callout>
      </Show>
      <Show when={p.onSubmit || p.actions}>
        <div class="sp-form__actions">
          {p.actions}
          <Show when={p.onSubmit}>
            <Button type="submit" variant="primary" busy={busy()}>
              {p.submit ?? "Save"}
            </Button>
          </Show>
        </div>
      </Show>
    </form>
  )
}
