// The methods of a facet, from its schema as the hub offers it: each one's label, and a dialog that draws its input
// struct with SchemaForm, calls it and shows its output as it streams. A feature's actions are the methods of its
// facet host.<id>.f.<plugin>.<feature>, so the host's actions page lists them with this.

import { schema } from "@aiviarium/sparrow"
import { Button, Callout, Dialog, Empty, Rows } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show, untrack } from "solid-js"
import { atLeast } from "../format"
import { describe } from "../rpc"
import { type Facet, type FormSchema, formOf, withChoices } from "../schema"
import { show } from "../value"
import type { Ctx } from "./common"
import { SchemaForm } from "./schemaform"

/** A method as the panel lists it. */
export interface MethodInfo {
  /** Service.method, to call it by. */
  name: string
  label: string
  help?: string
  confirm?: string
  level: "view" | "use" | "manage"
  /** Its input's form; undefined when the input is not a struct (nor nothing). */
  form?: FormSchema
  /** It takes nothing: its input is unit. */
  unit: boolean
  output: "value" | "items" | "bytes"
}

const text = (v: unknown) => (typeof v === "string" && v ? v : undefined)

/** The methods of a facet's services, in their order. */
export function methodsOf(f: Facet): MethodInfo[] {
  return f.services.flatMap((s) =>
    s.methods.map((m): MethodInfo => {
      const a = m.annotations
      let form: FormSchema | undefined
      if (m.input === schema.T.unit) form = { fields: [], defaults: {} }
      else if (typeof m.input === "number")
        try {
          form = formOf(f, m.input)
        } catch {
          form = undefined
        }
      const level = text(a["sparrow.level"])
      return {
        name: `${s.name}.${m.name}`,
        label: text(a["rookery.ui.label"]) ?? text(a["ui.label"]) ?? m.name,
        help: text(a["rookery.ui.help"]) ?? text(a.doc),
        confirm: text(a["rookery.confirm"]),
        level: level === "manage" || level === "view" ? level : "use",
        form,
        unit: m.input === schema.T.unit,
        output: schema.isStream(m.output) ? "items" : schema.isByteStream(m.output) ? "bytes" : "value",
      }
    }),
  )
}

/** A method's output as lines, for choices: its items, or its result. */
async function collect(ctx: Ctx, facet: string, m: MethodInfo): Promise<string[]> {
  const call = ctx.api.rpc.open(facet, m.name, m.unit ? null : {}, { timeoutMs: 20_000 })
  const text: string[] = []
  if (m.output === "items") for await (const item of call) text.push(typeof item === "string" ? item : show(item))
  else text.push(show(await call.result()))
  return text
    .join("\n")
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
}

/** One run of a method: its input form, then its output as it comes. */
function RunMethod(p: { ctx: Ctx; facet: string; method: MethodInfo; all: MethodInfo[]; onClose: () => void }) {
  const [form, setForm] = createSignal(untrack(() => p.method.form))
  // A field whose choices name a method of the same facet offers that method's output lines.
  for (const field of untrack(() => p.method.form?.fields ?? [])) {
    const from = untrack(() => p.all.find((m) => m.name.endsWith(`.${field.choicesFrom}`)))
    if (!field.choicesFrom || !from) continue
    void (async () => {
      try {
        const lines = await collect(p.ctx, p.facet, from)
        const f = form()
        if (f) setForm(withChoices(f, { [field.key]: lines }))
      } catch {
        // Without its choices the field stays free text.
      }
    })()
  }
  const [out, setOut] = createSignal<string>()
  const [error, setError] = createSignal<string>()
  const [running, setRunning] = createSignal(false)
  let cancel: (() => void) | undefined
  const close = () => {
    cancel?.()
    p.onClose()
  }
  const run = async (input: Record<string, unknown>) => {
    setOut("")
    setError(undefined)
    setRunning(true)
    const m = p.method
    const call = p.ctx.api.rpc.open(p.facet, m.name, m.unit ? null : input)
    cancel = () => call.cancel()
    const add = (s: string) => setOut((x) => (x ?? "") + s)
    try {
      if (m.output === "items") for await (const item of call) add(typeof item === "string" ? `${item}\n` : `${show(item)}\n`)
      else if (m.output === "bytes") {
        const dec = new TextDecoder()
        for await (const b of call.byteChunks(0)) add(dec.decode(b, { stream: true }))
      } else add(show(await call.result()))
    } catch (e) {
      setError(describe(e))
    } finally {
      setRunning(false)
      cancel = undefined
    }
  }
  return (
    <Dialog open onClose={close} title={p.method.label} description={p.method.help} size="lg">
      <Show when={p.method.confirm}>{(q) => <Callout tone="warn">{q()}</Callout>}</Show>
      <Show when={form()} fallback={<Callout tone="warn">Its input is not a struct; the console cannot draw it.</Callout>}>
        {(f) => <SchemaForm schema={f()} submit={running() ? "Running…" : "Run"} onSubmit={run} />}
      </Show>
      <Show when={error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Show when={out() !== undefined}>
        <pre
          class="sp-mono sp-card"
          style={{ padding: "8px", "max-height": "50vh", overflow: "auto", "white-space": "pre-wrap" }}
          role="log"
          aria-label="Output"
        >
          {out()}
        </pre>
      </Show>
    </Dialog>
  )
}

/** The methods of a facet the hub offers, each with a Run button that opens its form. */
export function FacetMethods(p: { ctx: Ctx; facet: string; level?: "view" | "use" | "manage" }) {
  const [running, setRunning] = createSignal<MethodInfo>()
  const f = () => p.ctx.api.rpc.schema(p.facet)
  return (
    <Show when={f()} fallback={<Empty title="Not offered">The hub does not offer {p.facet} to you.</Empty>}>
      {(facet) => (
        <>
          <Rows
            items={methodsOf(facet()).map((m) => {
              const blocked = p.level && !atLeast(p.level, m.level) ? `needs ${m.level}` : undefined
              return {
                id: m.name,
                label: m.label,
                sub: [m.help, blocked].filter(Boolean).join(" ") || m.name,
                end: (
                  <Button size="sm" disabled={!!blocked} onClick={() => setRunning(m)}>
                    Run
                  </Button>
                ),
              }
            })}
          />
          <For each={running() ? [running()!] : []}>
            {(m) => (
              <RunMethod ctx={p.ctx} facet={p.facet} method={m} all={methodsOf(f()!)} onClose={() => setRunning(undefined)} />
            )}
          </For>
        </>
      )}
    </Show>
  )
}
