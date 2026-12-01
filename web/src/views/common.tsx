// What every screen of the console shares: the context it runs in, sections, and loaded data with its states.

import type { Ui } from "@aiviarium/sparrow-client/ui"
import { Callout, Empty, IconButton, Segmented } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createSignal, Errored, Loading as Pending, Show } from "solid-js"
import type { Api, JobRef } from "../api"
import type { CodeModule } from "../code/api"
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
  /** Loads the code editor's module (Monaco), which is lazy; absent where the client can't load it. */
  code?: () => Promise<CodeModule>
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
    <section class={["sp-view-stack", { "rk-fill": p.fill }]} aria-label={p.label}>
      {p.children}
    </section>
  )
}

/**
 * Draws loaded data inside Solid's boundaries: a line while it first loads, the failure with a retry, or the content.
 * A reload keeps the content on screen until the new value is in.
 */
export function Loading<T>(p: { data: Loaded<T>; children: (v: T) => JSX.Element; what?: string }) {
  const what = () => (p.what ? ` ${p.what}` : "")
  return (
    <Errored
      fallback={(err, reset) => (
        <Callout
          tone="danger"
          title={`Could not load${what()}`}
          actions={
            <IconButton
              icon="refresh"
              label="Try again"
              size="sm"
              onClick={() => {
                void p.data.reload()
                reset()
              }}
            />
          }
        >
          {describe((err() as { cause?: unknown })?.cause ?? err())}
        </Callout>
      )}
    >
      <Pending
        fallback={
          <div class="sp-muted sp-pad" role="status">
            Loading{what()}…
          </div>
        }
      >
        {p.children(p.data())}
      </Pending>
    </Errored>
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

/** One of the screens of a place that holds several. */
export interface Tab {
  id: string
  label: string
  /** Leave the screen out, such as when its facet is missing. */
  hidden?: () => boolean
  view: () => JSX.Element
}

const chosenTabs = new Map<string, ReturnType<typeof createSignal<string>>>()

/** Picks a screen of a place that holds several, for the next time it is drawn and while it is. */
export function chooseTab(id: string, tab: string) {
  const pick = chosenTabs.get(id)
  if (pick) pick[1](tab)
  else chosenTabs.set(id, createSignal(tab))
}

/**
 * A place made of several screens, with a segmented control over the chosen one. The choice is kept per place while
 * the console runs, so coming back opens the same screen.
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
      <div class="sp-view-stack">
        <Show when={shown().length > 1}>
          <div>
            <Segmented
              label="Screen"
              value={current()?.id}
              options={shown().map((t) => ({ value: t.id, label: t.label }))}
              onChange={choose}
            />
          </div>
        </Show>
        <Show when={current()} keyed>
          {(t) => t.view()}
        </Show>
      </div>
    )
  }
}
