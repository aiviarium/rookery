// Settings, as an editor of layered values: a setting resolves through the layers of the place it is read at
// (the server, a machine, each space from the outermost in, you, you in the space), and a value at one layer covers
// the ones before it unless one of them is locked. The page shows what each setting is here and where that comes
// from, and edits one layer at a time, which the picker at the top chooses.

import type { FieldSpec } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Control, Empty } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, onCleanup, Show } from "solid-js"
import type { Setting, SettingLayer, SettingLayerRef, SettingPlace, SettingScope, Space } from "../api"
import { load } from "../load"
import { fromValue, show, toValue } from "../value"
import { type Ctx, DataTable, Loading, Missing, Page, Section, useAction } from "./common"

/** A layer the picker offers, with what it is called and who it reaches. */
export interface LayerChoice extends SettingLayerRef {
  label: string
  sub: string
}

const LOCKABLE: SettingScope[] = ["default", "global", "host", "space"]

/** One of the client's own settings (spec/ui.md 5.5, sparrow.app.settings). */
export interface AppSetting {
  key: string
  title: string
  description?: string
  category: string
  kind: "boolean" | "enum" | "integer" | "text"
  options?: { value: string; label: string }[]
  value: unknown
  placeholder?: string
  restart?: boolean
}

/** The client's settings, which stay on the device. */
export interface AppSettings {
  list(): AppSetting[]
  set(key: string, value: unknown): Promise<void>
  onChange(cb: () => void): () => void
  readonly file?: string
}

const APP = "app"
const [appAsked, askApp] = createSignal(false)

/** Opens the settings view at the client's level next time it is drawn, or now while it is. */
export const showAppLevel = () => askApp(true)

/** The client's settings, while the client offers them, and a count that moves on every change. */
function useAppSettings(ctx: Ctx) {
  const [app, setApp] = createSignal<AppSettings | undefined>(ctx.caps?.get<AppSettings>("sparrow.app.settings"))
  const [version, bump] = createSignal(0)
  let stopChange: (() => void) | undefined
  const watch = (a: AppSettings | undefined) => {
    stopChange?.()
    stopChange = a?.onChange(() => bump((n) => n + 1))
  }
  watch(app())
  const stop = ctx.caps?.on<AppSettings>("sparrow.app.settings", (a) => {
    setApp(() => a)
    watch(a)
  })
  onCleanup(() => {
    stop?.()
    stopChange?.()
  })
  return { app, version }
}

function appField(s: AppSetting): FieldSpec {
  const base = { key: s.key, title: s.title, placeholder: s.placeholder }
  switch (s.kind) {
    case "boolean":
      return { ...base, kind: "boolean" }
    case "integer":
      return { ...base, kind: "number", step: 1 }
    case "enum":
      return { ...base, kind: "enum", options: s.options ?? [], required: true }
    default:
      return { ...base, kind: "longtext" }
  }
}

function AppRow(p: { ctx: Ctx; app: AppSettings; s: AppSetting }) {
  const act = useAction(p.ctx)
  const [draft, setDraft] = createSignal<unknown>(undefined)
  const value = () => (draft() === undefined ? p.s.value : draft())
  const dirty = () => draft() !== undefined && show(draft()) !== show(p.s.value)
  const save = (v: unknown) =>
    void act.run(
      `Saving ${p.s.title}`,
      async () => {
        await p.app.set(p.s.key, v)
        setDraft(undefined)
      },
      p.s.restart ? "Saved; it takes effect after a restart" : "Saved",
    )
  return (
    <div style={{ display: "grid", "grid-template-columns": "minmax(0, 1fr) minmax(220px, 320px)", gap: "16px" }}>
      <div style={{ "min-width": "0" }}>
        <div style={{ "font-weight": "600" }}>
          <span class="sp-muted" style={{ "font-weight": "400" }}>
            {p.s.category} ›{" "}
          </span>
          {p.s.title}
          <Show when={p.s.restart}>
            {" "}
            <Badge tone="neutral">after a restart</Badge>
          </Show>
        </div>
        <Show when={p.s.description}>
          <div class="sp-small sp-muted">{p.s.description}</div>
        </Show>
        <div class="sp-small sp-faint">
          <span class="sp-mono">{p.s.key}</span> · on this device
        </div>
      </div>
      <div style={{ display: "flex", "flex-direction": "column", gap: "6px" }}>
        <Control
          id={`app-setting-${p.s.key}`}
          spec={appField(p.s)}
          value={value()}
          onChange={(v) => (p.s.kind === "boolean" ? save(v) : setDraft(v))}
        />
        <Show when={p.s.kind !== "boolean"}>
          <div style={{ display: "flex", "justify-content": "flex-end" }}>
            <Button size="sm" variant="primary" disabled={!dirty() || act.busy()} onClick={() => save(value())}>
              Save
            </Button>
          </div>
        </Show>
      </div>
    </div>
  )
}

/** The spaces from the outermost to the one named, by their parents. */
export function spaceChain(spaces: readonly Space[], id: string | undefined): Space[] {
  const out: Space[] = []
  const seen = new Set<string>()
  let at = spaces.find((s) => s.id === id)
  while (at && !seen.has(at.id)) {
    seen.add(at.id)
    out.unshift(at)
    at = at.parent ? spaces.find((s) => s.id === at?.parent) : undefined
  }
  return out
}

/** The layers of a place, the most personal first, as the picker lists them. */
export function layerChoices(place: SettingPlace, chain: readonly Space[], hostName?: string): LayerChoice[] {
  const out: LayerChoice[] = []
  const leaf = chain[chain.length - 1]
  if (place.space && leaf)
    out.push({ scope: "member", space: place.space, label: `You in ${leaf.name}`, sub: "Only you, only here" })
  out.push({ scope: "user", label: "You", sub: "Only you, everywhere" })
  for (const s of [...chain].reverse())
    out.push({ scope: "space", space: s.id, label: s.name, sub: s.personal ? "Your personal space" : `Everyone in ${s.name}` })
  if (place.host) out.push({ scope: "host", host: place.host, label: hostName ?? "This machine", sub: "This machine" })
  out.push({ scope: "global", label: "Server", sub: "Everyone on this server · administrators change it" })
  return out
}

export const sameLayer = (a: SettingLayerRef, b: SettingLayerRef) =>
  a.scope === b.scope &&
  (a.space ?? "") === (b.space ?? "") &&
  (a.host ?? "").replace(/-/g, "") === (b.host ?? "").replace(/-/g, "")

/** The layer a setting's value comes from: the last one set, unless a locked one before it holds. */
export function winner(s: Setting): SettingLayer | undefined {
  let won: SettingLayer | undefined
  for (const l of s.layers ?? []) {
    if (!l.set) continue
    won = l
    if (l.locked) break
  }
  return won
}

/** What a layer is called in "from …". */
export function layerName(l: SettingLayerRef, choices: readonly LayerChoice[]): string {
  if (l.scope === "default") return "the changed default"
  if (l.scope === "fixed" || l.scope === "deployment") return "the server's config"
  return choices.find((c) => sameLayer(c, l))?.label ?? l.scope
}

/** The form control for a setting's type. */
export function fieldOf(s: Setting): FieldSpec {
  const d = s.declaration
  const base = { key: s.key, title: d?.title ?? s.key, unit: d?.unit, min: d?.minimum, max: d?.maximum }
  switch (d?.type) {
    case "boolean":
      return { ...base, kind: "boolean" }
    case "integer":
      return { ...base, kind: "number", step: 1 }
    case "number":
      return { ...base, kind: "number" }
    case "enum":
      return { ...base, kind: "enum", options: (d.choices ?? []).map((c) => ({ value: c, label: c })) }
    case "text":
      return { ...base, kind: "longtext" }
    case "secret":
      return { ...base, kind: "secret" }
    case "json":
      return { ...base, kind: "json" }
    default:
      return { ...base, kind: "text" }
  }
}

function Row(p: { ctx: Ctx; s: Setting; layer: LayerChoice; choices: LayerChoice[]; reload: () => Promise<void> }) {
  const act = useAction(p.ctx)
  const d = () => p.s.declaration
  const here = () => p.s.layers?.find((l) => sameLayer(l, p.layer))
  const editable = () => (p.s.editable ?? []).some((l) => sameLayer(l, p.layer))
  const allowed = () => !!here()
  const won = () => winner(p.s)
  const lockedAbove = () => {
    const w = won()
    if (!w?.locked || sameLayer(w, p.layer)) return undefined
    // The server's config fixes a value for every level.
    if (w.scope === "fixed") return w
    const layers = p.s.layers ?? []
    // A lock holds over the layers after it in the chain.
    return layers.indexOf(w) < layers.findIndex((l) => sameLayer(l, p.layer)) ? w : undefined
  }
  const secret = () => d()?.type === "secret"
  // A lock means something only where a later layer could set the value.
  const canLock = () => {
    const layers = p.s.layers ?? []
    const at = layers.findIndex((l) => sameLayer(l, p.layer))
    return LOCKABLE.includes(p.layer.scope) && at >= 0 && at < layers.length - 1
  }
  const initial = () => {
    if (secret()) return ""
    if (here()?.set) return fromValue(here()?.value)
    return fromValue(p.s.value)
  }
  const [draft, setDraft] = createSignal<unknown>(undefined)
  const [lock, setLock] = createSignal<boolean | undefined>(undefined)
  const value = () => (draft() === undefined ? initial() : draft())
  const locking = () => lock() ?? !!here()?.locked
  const dirty = () =>
    (draft() !== undefined && show(draft()) !== show(here()?.set ? fromValue(here()?.value) : undefined)) ||
    (lock() !== undefined && lock() !== !!here()?.locked)
  const save = () =>
    void act.run(
      "Saving",
      async () => {
        await p.ctx.api.settings.set(p.s.namespace, p.s.key, toValue(value()), p.layer, canLock() ? locking() : undefined)
        setDraft(undefined)
        setLock(undefined)
        await p.reload()
      },
      "Saved",
    )
  const reset = () =>
    void act.run(
      "Taking the value away",
      async () => {
        await p.ctx.api.settings.reset(p.s.namespace, p.s.key, p.layer)
        setDraft(undefined)
        setLock(undefined)
        await p.reload()
      },
      "Taken away",
    )
  const from = () => {
    const w = won()
    if (!w) return p.s.from === "default" ? "Default" : "Not set"
    return sameLayer(w, p.layer) ? "Set here" : `From ${layerName(w, p.choices)}`
  }
  return (
    <div
      style={{
        display: "grid",
        "grid-template-columns": "minmax(0, 1fr) minmax(220px, 320px)",
        gap: "16px",
      }}
    >
      <div style={{ "min-width": "0" }}>
        <div style={{ display: "flex", gap: "8px", "align-items": "center", "flex-wrap": "wrap" }}>
          <span style={{ "font-weight": "600" }}>
            <Show when={d()?.category}>
              <span class="sp-muted" style={{ "font-weight": "400" }}>
                {d()?.category} ›{" "}
              </span>
            </Show>
            {d()?.title ?? p.s.key}
          </span>
          <Show when={here()?.set}>
            <Badge tone="info">Modified here</Badge>
          </Show>
          <Show when={lockedAbove()}>{(w) => <Badge tone="warn">Locked by {layerName(w(), p.choices)}</Badge>}</Show>
          <Show when={here()?.locked}>
            <Badge tone="warn">Locked here</Badge>
          </Show>
        </div>
        <Show when={d()?.description}>
          <div class="sp-small sp-muted">{d()?.description}</div>
        </Show>
        <div class="sp-small sp-faint">
          <span class="sp-mono">{p.s.key}</span> · {from()}
          <Show when={!secret() && p.s.value !== undefined}> · is {show(fromValue(p.s.value)) || "empty"}</Show>
          <Show when={secret() && p.s.from}> · a secret is set</Show>
        </div>
      </div>
      <div style={{ display: "flex", "flex-direction": "column", gap: "6px" }}>
        <Show when={allowed()} fallback={<span class="sp-small sp-faint">Not set at this level.</span>}>
          <Show
            when={editable() && !lockedAbove()}
            fallback={
              <span class="sp-small sp-faint">
                {lockedAbove() ? "Locked above" : "Only those who manage this level change it"}
              </span>
            }
          >
            <Control
              id={`setting-${p.s.key}-${p.layer.scope}`}
              spec={{ ...fieldOf(p.s), stored: secret() && !!here()?.set }}
              value={value()}
              onChange={(v) => setDraft(v)}
            />
            <div style={{ display: "flex", gap: "6px", "align-items": "center", "flex-wrap": "wrap" }}>
              <Show when={canLock()}>
                <label class="sp-check sp-small" title="Keep the levels below from changing it">
                  <input type="checkbox" checked={locking()} onChange={(e) => setLock(e.currentTarget.checked)} /> Lock
                </label>
              </Show>
              <span style={{ flex: "1" }} />
              <Show when={here()?.set}>
                <Button size="sm" variant="ghost" onClick={reset}>
                  Reset
                </Button>
              </Show>
              <Button size="sm" variant="primary" disabled={!dirty()} onClick={save}>
                Save
              </Button>
            </div>
          </Show>
        </Show>
      </div>
    </div>
  )
}

/**
 * Every setting at a place: in a space, on a machine, or neither (the server and you). `namespace` limits it to one
 * namespace; `initial` picks the layer it opens at.
 */
export function SettingsPage(p: {
  ctx: Ctx
  space?: string
  host?: string
  hostName?: string
  namespace?: string
  initial?: SettingScope
  title?: string
}) {
  const ctx = p.ctx
  if (!ctx.api.has("rookery.settings")) return <Missing facet="rookery.settings" what="Settings" />
  const place: SettingPlace = { space: p.space, host: p.host }
  const spaces = load(() => (p.space && ctx.api.has("rookery.spaces") ? ctx.api.spaces.list() : Promise.resolve([] as Space[])))
  const all = load(async () => {
    const names = p.namespace ? [p.namespace] : (await ctx.api.settings.namespaces()).map((n) => n.namespace)
    const out: { namespace: string; settings: Setting[] }[] = []
    for (const ns of names) out.push({ namespace: ns, settings: await ctx.api.settings.list(ns, place) })
    return out
  })
  const choices = createMemo(() => layerChoices(place, spaceChain(spaces.value() ?? [], p.space), p.hostName))
  const [picked, pick] = createSignal<LayerChoice>()
  const layer = () =>
    picked() ?? choices().find((c) => c.scope === (p.initial ?? "user")) ?? choices().find((c) => c.scope === "user")!
  const [query, setQuery] = createSignal("")
  const [modified, setModified] = createSignal(false)
  const matches = (s: Setting) => {
    const q = query().trim().toLowerCase()
    if (modified() && !s.layers?.find((l) => sameLayer(l, layer()))?.set) return false
    if (!q) return true
    return [s.key, s.declaration?.title, s.declaration?.description, s.declaration?.category].some((x) =>
      x?.toLowerCase().includes(q),
    )
  }
  const changedHere = () =>
    (all.value() ?? []).reduce(
      (n, g) => n + g.settings.filter((s) => s.layers?.find((l) => sameLayer(l, layer()))?.set).length,
      0,
    )
  const choiceKey = (c: LayerChoice) => `${c.scope}:${c.space ?? ""}:${c.host ?? ""}`
  const { app, version } = useAppSettings(ctx)
  // The client's level is the first one, when the client has settings and this page is not a space's or a machine's.
  const offersApp = () => !!app() && !p.space && !p.host
  const onApp = () => offersApp() && appAsked()
  const appRows = () => {
    version()
    const q = query().trim().toLowerCase()
    return (app()?.list() ?? []).filter(
      (s) => !q || [s.key, s.title, s.description, s.category].some((x) => x?.toLowerCase().includes(q)),
    )
  }
  const levelPicker = (current: string) => (
    <div style={{ flex: "0 1 200px", "min-width": "140px" }} title={onApp() ? "Only this device" : layer().sub}>
      <Control
        id="settings-level"
        spec={{
          key: "level",
          kind: "enum",
          title: "Level",
          required: true,
          options: [
            ...(offersApp() ? [{ value: APP, label: "This app" }] : []),
            ...choices().map((c) => ({ value: choiceKey(c), label: c.label })),
          ],
        }}
        value={current}
        onChange={(v) => {
          if (v === APP) return askApp(true)
          askApp(false)
          const c = choices().find((x) => choiceKey(x) === v)
          if (c) pick(c)
        }}
      />
    </div>
  )
  const rows = (groups: { namespace: string; settings: Setting[] }[]) =>
    groups.flatMap((g) => g.settings.filter(matches).map((s) => ({ group: g.namespace, s })))
  const groupName = (ns: string) => (ns === "rookery" ? "Rookery" : ns)
  return (
    <Page label={p.title ?? "Settings"}>
      <Section
        title={p.title ?? "Settings"}
        sub="A value covers the levels below it, unless one of them locked it. You change one level at a time."
      />
      <Show when={onApp() && app()}>
        {(a) => (
          <DataTable
            label="This app's settings"
            rows={appRows()}
            key={(r) => r.key}
            search={{ value: query(), onInput: setQuery, placeholder: "Find a setting" }}
            head={false}
            tools={levelPicker(APP)}
            empty={<Empty icon="search" title="Nothing matches" />}
            columns={[{ key: "setting", title: "Setting", render: (r) => <AppRow ctx={ctx} app={a()} s={r} /> }]}
          />
        )}
      </Show>
      <Show when={!onApp()}>
        <Loading data={all} what="the settings">
          {(groups) => (
            <Show
              when={groups.some((g) => g.settings.length)}
              fallback={<Empty title="No settings">Rookery and its plugins declare settings; none are declared yet.</Empty>}
            >
              <Show when={layer()} keyed>
                {(l) => (
                  <DataTable
                    label="Settings"
                    rows={rows(groups)}
                    key={(r) => `${r.s.namespace}/${r.s.key}`}
                    group={groups.length > 1 ? (r) => groupName(r.group) : undefined}
                    search={{ value: query(), onInput: setQuery, placeholder: "Find a setting" }}
                    dim={(r) => !r.s.layers?.some((x) => sameLayer(x, l))}
                    head={false}
                    tools={
                      <>
                        {levelPicker(choiceKey(l))}
                        <label class="sp-check sp-small" style={{ "white-space": "nowrap" }}>
                          <input type="checkbox" checked={modified()} onChange={(e) => setModified(e.currentTarget.checked)} />
                          {` Only changed here (${changedHere()})`}
                        </label>
                      </>
                    }
                    empty={<Empty icon="search" title="Nothing matches" />}
                    columns={[
                      {
                        key: "setting",
                        title: "Setting",
                        render: (r) => <Row ctx={ctx} s={r.s} layer={l} choices={choices()} reload={all.reload} />,
                      },
                    ]}
                  />
                )}
              </Show>
            </Show>
          )}
        </Loading>
      </Show>
    </Page>
  )
}
