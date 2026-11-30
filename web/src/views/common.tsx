// What every screen of the console shares: the context it runs in, sections, and loaded data with its states.

import type { Ui } from "@aiviarium/sparrow-client/ui"
import { Callout, Empty, IconButton } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createSignal, For, Show } from "solid-js"
import type { Api, JobRef } from "../api"
import type { CollabModule, EditorModule } from "../editor/api"
import { principalLabel } from "../format"
import type { Loaded } from "../load"
import { describe } from "../rpc"

/** What the console's screens work with. */
export interface Ctx {
  api: Api
  ui: Ui
  /** The namespace of every id the console registers: its facet's name. */
  ns: string
  /** The client's capability bus (spec/ui.md 5.4, 5.5), when the console runs in one. */
  caps?: Caps
  /** Tells the shell again who the person is, after they changed their profile (spec/ui.md 5.7). */
  describeMe?: () => void
  /** Loads the rich-text editor's module, which is lazy; absent where the client can't load it. */
  editor?: () => Promise<EditorModule>
  /** Loads the collab module (Yjs), lazy too, for fields on shared documents; it loads the editor's first. */
  collab?: () => Promise<CollabModule>
}

/** What the console uses of the client's capability bus. */
export interface Caps {
  get<T>(key: string): T | undefined
  on<T>(key: string, cb: (v: T | undefined) => void): () => void
  provide<T>(key: string, v: T): () => void
}

/** Kinds of the refs the console opens (spec/ui.md 5.1). */
/**
 * Whether Sparrow's immersive renderer draws the views now: they fill the stage and leave out the console's detail.
 * A hub whose kit has no renderer() is the console.
 */
export const immersive = (ctx: Ctx) => (ctx.ui as { renderer?: () => string }).renderer?.() === "immersive"

export const kinds = (ns: string) => ({
  host: `${ns}.host`,
  session: `${ns}.session`,
  job: `${ns}.job`,
  group: `${ns}.group`,
  plugin: `${ns}.plugin`,
  file: `${ns}.file`,
  service: `${ns}.service`,
  machine: `${ns}.machine`,
  space: `${ns}.space`,
})

export function Section(p: { title: JSX.Element; sub?: JSX.Element; end?: JSX.Element; children?: JSX.Element }) {
  return (
    <section class="sp-section">
      <div class="sp-section__head">
        <div>
          <div class="sp-section__title">{p.title}</div>
          <Show when={p.sub}>
            <div class="sp-section__sub">{p.sub}</div>
          </Show>
        </div>
        <Show when={p.end}>
          <div class="sp-section__end">{p.end}</div>
        </Show>
      </div>
      {p.children}
    </section>
  )
}

/**
 * A screen's frame: a column of sections. It adds no padding of its own: the shell's column has it, so every screen
 * lines up with the trail above it and with the others.
 */
/** A view's page. `fill` takes the height its renderer gives it, for a view that is one big thing (a desktop). */
export function Page(p: { children?: JSX.Element; label?: string; fill?: boolean }) {
  return (
    <section
      style={{ display: "flex", "flex-direction": "column", gap: "16px", ...(p.fill ? { flex: "1", "min-height": "0" } : {}) }}
      aria-label={p.label}
    >
      {p.children}
    </section>
  )
}

/** Draws loaded data: a spinner while loading the first time, the error with a retry, or the content. */
export function Loading<T>(p: { data: Loaded<T>; children: (v: T) => JSX.Element; what?: string }) {
  return (
    <Show
      when={p.data.value() !== undefined}
      fallback={
        <Show
          when={p.data.error()}
          fallback={
            <div class="sp-muted sp-pad" role="status">
              Loading{p.what ? ` ${p.what}` : ""}…
            </div>
          }
        >
          {(err) => (
            <Callout
              tone="danger"
              title={`Could not load${p.what ? ` ${p.what}` : ""}`}
              actions={<IconButton icon="refresh" label="Try again" size="sm" onClick={() => void p.data.reload()} />}
            >
              {err()}
            </Callout>
          )}
        </Show>
      }
    >
      <Show when={p.data.error()}>{(err) => <Callout tone="warn">{err()}</Callout>}</Show>
      {p.children(p.data.value() as T)}
    </Show>
  )
}

/** What to draw when the server has no such facet: what is missing, and that it is not the person's fault. */
export function Missing(p: { facet: string; what: string }) {
  return (
    <Empty icon="info" title={`${p.what} are not available`}>
      This server does not offer {p.facet} to you.
    </Empty>
  )
}

const peopleCache = new WeakMap<Api, () => ReadonlyMap<string, string>>()

/** Names people for display: a principal such as user:<subject> becomes the person's name once the people are loaded, and stays the principal's label when they can't be. */
export function usePeople(ctx: Ctx): (principal: string) => string {
  let names = peopleCache.get(ctx.api)
  if (!names) {
    const [get, set] = createSignal<ReadonlyMap<string, string>>(new Map())
    names = get
    peopleCache.set(ctx.api, get)
    if (ctx.api.has("rookery.users")) {
      ctx.api.users
        .list()
        .then((us) => set(new Map(us.map((u) => [u.principal, u.name]))))
        .catch(() => {})
    }
  }
  const n = names
  return (p) => n().get(p) || principalLabel(p)
}

/** A button's action: runs it, shows a toast for its error, and is busy while it runs. */
export function useAction(ctx: Ctx) {
  const [busy, setBusy] = createSignal(false)
  const run = async (what: string, f: () => Promise<unknown>, done?: string) => {
    if (busy()) return
    setBusy(true)
    try {
      await f()
      if (done) ctx.ui.toast({ title: done, tone: "ok" })
    } catch (e) {
      ctx.ui.toast({ title: `${what} failed`, description: describe(e), tone: "danger", duration: 10_000 })
    } finally {
      setBusy(false)
    }
  }
  return { busy, run }
}

/** Says a job started, with a way to follow it. */
export function jobStarted(ctx: Ctx, what: string, j: JobRef) {
  const k = kinds(ctx.ns)
  ctx.ui.toast({
    title: what,
    description: "It runs as a job.",
    tone: "info",
    action: { label: "Follow", run: () => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
  })
}

/** Copies text to the clipboard and says so. */
export async function copy(ctx: Ctx, text: string, what = "Copied") {
  try {
    await navigator.clipboard.writeText(text)
    ctx.ui.toast({ title: what, tone: "ok", duration: 2000 })
  } catch {
    ctx.ui.toast({ title: "Copy it by hand", description: text, tone: "warn" })
  }
}

/** A block of text to copy, such as a command. */
export function CopyBlock(p: { ctx: Ctx; text: string; label?: string }) {
  return (
    <figure style={{ display: "flex", gap: "8px", "align-items": "flex-start", margin: "0" }} aria-label={p.label}>
      <pre
        class="sp-mono sp-card"
        style={{ flex: "1", margin: "0", padding: "8px", "white-space": "pre-wrap", "word-break": "break-all" }}
      >
        {p.text}
      </pre>
      <IconButton icon="copy" label={`Copy ${p.label ?? "it"}`} onClick={() => void copy(p.ctx, p.text)} />
    </figure>
  )
}

/** One tab of a place that holds several screens. */
export interface Tab {
  id: string
  label: string
  /** Leave the tab out, such as when its facet is missing. */
  hidden?: () => boolean
  view: () => JSX.Element
}

const chosenTabs = new Map<string, ReturnType<typeof createSignal<string>>>()

/** Picks a tab of a tabbed place, for the next time it is drawn and while it is. */
export function chooseTab(id: string, tab: string) {
  const pick = chosenTabs.get(id)
  if (pick) pick[1](tab)
  else chosenTabs.set(id, createSignal(tab))
}

/**
 * A place made of several screens: a row of tabs over the chosen one. The choice is kept per place while the console
 * runs, so coming back opens the same tab.
 */
export function tabbed(id: string, tabs: Tab[]): () => JSX.Element {
  return function Tabbed() {
    let pick = chosenTabs.get(id)
    if (!pick) {
      pick = createSignal(tabs[0]?.id ?? "")
      chosenTabs.set(id, pick)
    }
    const [chosen, choose] = pick
    const shown = () => tabs.filter((t) => !t.hidden?.())
    const current = () => shown().find((t) => t.id === chosen()) ?? shown()[0]
    return (
      <div style={{ display: "flex", "flex-direction": "column", gap: "16px" }}>
        <Show when={shown().length > 1}>
          <div class="sp-tabs" role="tablist" style={{ "overflow-x": "auto", "scrollbar-width": "none" }}>
            <For each={shown()}>
              {(t) => (
                <button
                  type="button"
                  class="sp-tab"
                  role="tab"
                  aria-selected={current()?.id === t.id ? "true" : "false"}
                  onClick={() => choose(t.id)}
                >
                  {t.label}
                </button>
              )}
            </For>
          </div>
        </Show>
        <Show when={current()} keyed>
          {(t) => t.view()}
        </Show>
      </div>
    )
  }
}

/** A column of a DataTable. */
export interface DataColumn<T> {
  key: string
  title: string
  width?: string
  align?: "end"
  render: (row: T) => JSX.Element
}

/**
 * A table to search: the search box and its filters sit in the table's own head, so they read as part of it. The
 * caller filters the rows; `group` puts a heading row before each run of rows with the same group, in their order.
 */
export function DataTable<T>(p: {
  label: string
  rows: T[]
  key: (row: T) => string
  columns: DataColumn<T>[]
  search: { value: string; onInput: (v: string) => void; placeholder: string }
  /** Filters and pickers on the head's end. */
  tools?: JSX.Element
  /** A line under the head, such as what the filters mean. */
  note?: JSX.Element
  group?: (row: T) => string
  /** Shown when no row is left. */
  empty?: JSX.Element
  dim?: (row: T) => boolean
  /** Leave out the row of column titles, for a table of one column. */
  head?: boolean
}) {
  const runs = () => {
    const out: { group: string; rows: T[] }[] = []
    for (const r of p.rows) {
      const g = p.group?.(r) ?? ""
      const last = out[out.length - 1]
      if (last && last.group === g) last.rows.push(r)
      else out.push({ group: g, rows: [r] })
    }
    return out
  }
  const cell = { padding: "12px 14px", "vertical-align": "top" } as const
  return (
    <section
      aria-label={p.label}
      style={{
        border: "1px solid var(--sp-line)",
        "border-radius": "var(--sp-radius-lg)",
        background: "var(--sp-surface)",
        overflow: "hidden",
      }}
    >
      <div
        style={{
          display: "flex",
          gap: "8px",
          "align-items": "center",
          "flex-wrap": "wrap",
          padding: "10px 12px",
          "border-bottom": "1px solid var(--sp-line)",
        }}
      >
        <input
          class="sp-input"
          type="search"
          style={{ flex: "1 1 200px", "min-width": "0" }}
          placeholder={p.search.placeholder}
          aria-label={p.search.placeholder}
          value={p.search.value}
          onInput={(e) => p.search.onInput(e.currentTarget.value)}
        />
        {p.tools}
      </div>
      <Show when={p.note}>
        <div class="sp-small sp-muted" style={{ padding: "8px 14px", "border-bottom": "1px solid var(--sp-line)" }}>
          {p.note}
        </div>
      </Show>
      <Show when={p.rows.length} fallback={<div style={{ padding: "12px" }}>{p.empty}</div>}>
        <table class="sp-table" style={{ "table-layout": "fixed" }}>
          <thead hidden={p.head === false}>
            <tr>
              <For each={p.columns}>
                {(c) => (
                  <th style={{ width: c.width, "text-align": c.align === "end" ? "right" : "left", padding: "0 14px" }}>
                    {c.title}
                  </th>
                )}
              </For>
            </tr>
          </thead>
          <tbody>
            <For each={runs()}>
              {(run) => (
                <>
                  <Show when={run.group}>
                    <tr>
                      <th
                        colspan={p.columns.length}
                        style={{
                          padding: "16px 14px 4px",
                          "border-bottom": "0",
                          color: "var(--sp-text-3)",
                          "font-size": "var(--sp-fs-caption)",
                          "font-weight": "600",
                          "letter-spacing": "0.06em",
                          "text-transform": "uppercase",
                          background: "transparent",
                        }}
                      >
                        {run.group}
                      </th>
                    </tr>
                  </Show>
                  <For each={run.rows}>
                    {(r) => (
                      <tr data-key={p.key(r)} style={{ opacity: p.dim?.(r) ? 0.55 : 1 }}>
                        <For each={p.columns}>
                          {(c) => <td style={{ ...cell, "text-align": c.align === "end" ? "right" : "left" }}>{c.render(r)}</td>}
                        </For>
                      </tr>
                    )}
                  </For>
                </>
              )}
            </For>
          </tbody>
        </table>
      </Show>
    </section>
  )
}
