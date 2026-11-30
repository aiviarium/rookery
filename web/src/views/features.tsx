// Choosing a host's plugin features: one picker for a profile and for a machine being made. It lists the
// installed plugins' features for the host type, with what each does and needs, finds them by text, and draws
// each chosen feature's config from its Config struct with SchemaForm. Nobody types an id.

import { Badge, Callout, Control, Empty } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, Show } from "solid-js"
import type { Catalogue, FeatureUse, HostType, PluginInfo, Problem } from "../api"
import { decodeFacet, type FormSchema, formOf, problemsAt } from "../schema"
import { fromValueMap, toValueMap } from "../value"
import { DataTable } from "./common"
import { SchemaForm } from "./schemaform"

export type FeatureInfo = Catalogue["features"][number]

/** The form of a feature's config: from the catalogue's facet, else its plugin's stored definition. */
export function featureForm(
  catalogue: Catalogue | undefined,
  plugins: readonly PluginInfo[],
  feature: string,
): FormSchema | undefined {
  const bytes = (): Uint8Array | undefined => {
    const c = catalogue?.features.find((f) => f.feature === feature)?.facet
    if (c?.length) return c
    const [plugin, id] = feature.split("/")
    return plugins.find((p) => p.id === plugin)?.definition.features.find((f) => f.id === id)?.facet
  }
  const b = bytes()
  if (!b?.length) return undefined
  try {
    return formOf(decodeFacet(b), "Config")
  } catch {
    return undefined
  }
}

interface Entry {
  key: number
  feature: string
}

/** The features chosen so far, in the order they apply, each with its config as the form has it. */
export interface FeatureDraft {
  entries: () => Entry[]
  config: (key: number) => Record<string, unknown> | undefined
  setConfig: (key: number, v: Record<string, unknown>) => void
  has: (feature: string) => boolean
  /** Adds a feature, after the features it needs that are not chosen yet; gives what it added. */
  add: (feature: string) => string[]
  remove: (key: number) => void
  move: (i: number, by: number) => void
  /** As a profile holds them. */
  uses: () => FeatureUse[]
  /**
   * Switches on the features recommended for a type, and off the ones an earlier call switched on for another type
   * that nobody has touched since.
   */
  recommend: (type: HostType) => void
}

/** Whether a feature is on by default for a host type. */
export const recommendedFor = (f: FeatureInfo | undefined, type: HostType) =>
  !!f && f.types.includes(type) && (f.recommended ?? []).includes(type)

export function featureDraft(catalogue: Catalogue, initial: readonly FeatureUse[] = [], changed?: () => void): FeatureDraft {
  let next = 0
  const values = new Map<number, Record<string, unknown>>()
  // cur is what entries will be once Solid flushes, for the writes that follow in the same tick.
  let cur: Entry[] = initial.map((u) => {
    const key = next++
    values.set(key, fromValueMap(u.config))
    return { key, feature: u.feature }
  })
  const [entries, setEntries] = createSignal<Entry[]>(cur)
  const put = (l: Entry[]) => {
    cur = l
    setEntries(l)
  }
  const has = (feature: string) => entries().some((e) => e.feature === feature)
  // The features recommend switched on that nobody has touched since.
  const auto = new Set<string>()
  const keyOf = (feature: string) => cur.find((e) => e.feature === feature)?.key
  const add = (feature: string) => {
    const out: string[] = []
    const chosen = new Set(cur.map((e) => e.feature))
    const visit = (f: string, seen: Set<string>) => {
      if (chosen.has(f) || seen.has(f)) return
      seen.add(f)
      for (const r of catalogue.features.find((x) => x.feature === f)?.requires ?? []) visit(r, seen)
      chosen.add(f)
      out.push(f)
    }
    visit(feature, new Set())
    if (!out.length) return out
    put([
      ...cur,
      ...out.map((f) => {
        const key = next++
        values.set(key, {})
        return { key, feature: f }
      }),
    ])
    changed?.()
    return out
  }
  const remove = (key: number) => {
    put(cur.filter((e) => e.key !== key))
    values.delete(key)
    changed?.()
  }
  const touch = (key: number) => {
    const e = cur.find((x) => x.key === key)
    if (e) auto.delete(e.feature)
  }
  return {
    entries,
    config: (key) => values.get(key),
    setConfig: (key, v) => {
      touch(key)
      values.set(key, v)
      changed?.()
    },
    has,
    add(feature) {
      auto.delete(feature)
      return add(feature)
    },
    remove(key) {
      touch(key)
      remove(key)
    },
    move(i, by) {
      const l = [...cur]
      const j = i + by
      if (j < 0 || j >= l.length) return
      ;[l[i], l[j]] = [l[j]!, l[i]!]
      put(l)
      changed?.()
    },
    uses: () => cur.map((e) => ({ feature: e.feature, config: toValueMap(values.get(e.key) ?? {}) })),
    recommend(type) {
      const info = (f: string) => catalogue.features.find((x) => x.feature === f)
      const needed = (f: string) => cur.some((e) => !auto.has(e.feature) && info(e.feature)?.requires.includes(f))
      for (const f of [...auto]) {
        if (recommendedFor(info(f), type) || needed(f)) continue
        auto.delete(f)
        const key = keyOf(f)
        if (key !== undefined) remove(key)
      }
      for (const f of catalogue.features) if (recommendedFor(f, type)) for (const x of add(f.feature)) auto.add(x)
    },
  }
}

const matches = (f: FeatureInfo, plugin: string, q: string) =>
  !q || [f.label, f.feature, f.description ?? "", plugin].some((s) => s.toLowerCase().includes(q))

export interface FeaturePickerProps {
  draft: FeatureDraft
  catalogue: Catalogue
  plugins: readonly PluginInfo[]
  type: HostType
  /** A check's problems, with paths from the profile: features.<i>.config.<field>. */
  problems?: Problem[]
}

/**
 * Every feature the host type can take, in one list grouped by plugin. A feature is switched on where it is,
 * and its settings open under it, so nothing moves while choosing. Features apply in the order they were
 * switched on, each after the ones it needs.
 */
export function FeaturePicker(p: FeaturePickerProps) {
  const [query, setQuery] = createSignal("")
  const [onlyOn, setOnlyOn] = createSignal(false)
  const forms = new Map<string, FormSchema | undefined>()
  const formFor = (feature: string) => {
    if (!forms.has(feature)) forms.set(feature, featureForm(p.catalogue, p.plugins, feature))
    return forms.get(feature)
  }
  const info = (feature: string) => p.catalogue.features.find((f) => f.feature === feature)
  const label = (feature: string) => info(feature)?.label ?? feature
  const pluginLabel = (id: string) => p.plugins.find((x) => x.id === id)?.label ?? id
  const entryOf = (feature: string) => p.draft.entries().find((e) => e.feature === feature)
  const indexOf = (feature: string) => p.draft.entries().findIndex((e) => e.feature === feature)
  const neededBy = (feature: string) =>
    p.draft
      .entries()
      .filter((e) => info(e.feature)?.requires.includes(feature))
      .map((e) => label(e.feature))
  const missing = (feature: string) => (info(feature)?.requires ?? []).filter((r) => !p.draft.has(r))
  const forType = createMemo(() => p.catalogue.features.filter((f) => f.types.includes(p.type)))
  // Chosen features this type doesn't offer (another type's, or a plugin no longer installed) stay listed, to remove.
  const strays = createMemo(() => p.draft.entries().filter((e) => !forType().some((f) => f.feature === e.feature)))
  const groups = createMemo(() => {
    const q = query().trim().toLowerCase()
    const out: { plugin: string; features: FeatureInfo[] }[] = []
    for (const f of forType()) {
      if (!matches(f, pluginLabel(f.plugin), q)) continue
      if (onlyOn() && !p.draft.has(f.feature)) continue
      const g = out.find((x) => x.plugin === f.plugin)
      if (g) g.features.push(f)
      else out.push({ plugin: f.plugin, features: [f] })
    }
    return out
  })
  const at = (i: number) => problemsAt(p.problems ?? [], ["features", String(i), "config"]).byField
  const featureProblem = (i: number) =>
    (p.problems ?? []).find((x) => x.path[0] === "features" && x.path[1] === String(i) && x.path[2] === "feature")?.message
  const toggle = (feature: string, on: boolean) => {
    if (on) p.draft.add(feature)
    else {
      const e = entryOf(feature)
      if (e) p.draft.remove(e.key)
    }
  }
  const settings = (feature: string) => {
    const e = entryOf(feature)!
    const i = () => indexOf(feature)
    const form = formFor(feature)
    return (
      <div class="sp-option__body">
        <Show when={featureProblem(i())}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
        <Show when={missing(feature).length}>
          <Callout tone="warn">It needs {missing(feature).map(label).join(", ")} before it.</Callout>
        </Show>
        <Show
          when={form}
          fallback={
            <div class="sp-muted">
              <Show when={info(feature)} fallback={<Badge tone="warn">not installed</Badge>}>
                No plugin defines settings for it.
              </Show>
            </div>
          }
        >
          {(f) => (
            <Show when={f().fields.length} fallback={<div class="sp-muted">It has no settings.</div>}>
              <SchemaForm
                schema={f()}
                value={p.draft.config(e.key)}
                problems={at(i())}
                onChange={(v) => p.draft.setConfig(e.key, v)}
              />
            </Show>
          )}
        </Show>
      </div>
    )
  }
  const body = (feature: string, f: FeatureInfo | undefined, tag: string, group: string) => {
    const on = () => p.draft.has(feature)
    const by = () => neededBy(feature)
    return (
      <div style={{ display: "flex", "flex-direction": "column", gap: "4px", "min-width": "0" }}>
        <div style={{ "font-weight": "600" }}>
          <span class="sp-muted" style={{ "font-weight": "400" }}>
            {group} ›{" "}
          </span>
          {label(feature)} <span class="sp-option__tag">{tag}</span>
          <Show when={recommendedFor(f, p.type)}>
            {" "}
            <Badge tone="ok">recommended</Badge>
          </Show>
        </div>
        <Show when={f?.description}>
          <div class="sp-small sp-muted">{f!.description}</div>
        </Show>
        <Show when={(f && (f.requires.length || f.offers.length)) || by().length}>
          <div class="sp-small sp-faint">
            <Show when={f?.requires.length}>Needs {f!.requires.map(label).join(", ")}. </Show>
            <Show when={f?.offers.length}>Lets a nest make {f!.offers.join(", ")} machines. </Show>
            <Show when={on() && by().length}>Needed by {by().join(", ")}.</Show>
          </div>
        </Show>
        <Show when={on()}>{settings(feature)}</Show>
      </div>
    )
  }
  const use = (feature: string) => {
    const on = () => p.draft.has(feature)
    const by = () => neededBy(feature)
    return (
      <label class="sp-check" title={on() && by().length ? `Needed by ${by().join(", ")}` : undefined}>
        <input
          type="checkbox"
          role="switch"
          aria-checked={on() ? "true" : "false"}
          aria-label={`Use ${label(feature)}`}
          checked={on()}
          disabled={on() && by().length > 0}
          onChange={(ev) => toggle(feature, ev.currentTarget.checked)}
        />
      </label>
    )
  }
  type Item = { feature: string; f: FeatureInfo | undefined; tag: string; group: string }
  const items = (): Item[] => [
    ...strays().map((e) => ({
      feature: e.feature,
      f: info(e.feature),
      tag: e.feature.split("/")[1] ?? "",
      group: `Not offered for a ${p.type} · ${pluginLabel(e.feature.split("/")[0]!)}`,
    })),
    ...groups().flatMap((g) =>
      g.features.map((f) => ({ feature: f.feature, f, tag: f.feature.split("/")[1] ?? "", group: pluginLabel(g.plugin) })),
    ),
  ]
  return (
    <div class="rk-features">
      <DataTable
        label="Features"
        rows={items()}
        key={(r) => r.feature}
        search={{ value: query(), onInput: setQuery, placeholder: "Find a feature" }}
        tools={
          <Control
            id="rk-features-show"
            spec={{
              key: "show",
              kind: "enum",
              title: "Show",
              segmented: true,
              options: [
                { value: "all", label: "All" },
                { value: "on", label: `On · ${p.draft.entries().length}` },
              ],
            }}
            value={onlyOn() ? "on" : "all"}
            onChange={(v) => setOnlyOn(v === "on")}
          />
        }
        empty={
          <Empty icon="search" title={query() || onlyOn() ? "Nothing matches" : `No features for a ${p.type}`}>
            {query() || onlyOn() ? undefined : "Install a plugin that brings some."}
          </Empty>
        }
        columns={[
          { key: "feature", title: "Feature", render: (r) => body(r.feature, r.f, r.tag, r.group) },
          { key: "use", title: "Use", width: "64px", align: "end", render: (r) => use(r.feature) },
        ]}
      />
    </div>
  )
}
