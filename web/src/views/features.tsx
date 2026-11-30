// Choosing a host's plugin features: one picker for a profile and for a machine being made. It lists the
// installed plugins' features for the host type, with what each does and needs, finds them by text, and draws
// each chosen feature's config from its Config struct with SchemaForm. Nobody types an id.

import { Badge, Button, Callout, Empty, IconButton } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Show } from "solid-js"
import type { Catalogue, FeatureUse, HostType, PluginInfo, Problem } from "../api"
import { decodeFacet, type FormSchema, formOf, problemsAt } from "../schema"
import { fromValueMap, toValueMap } from "../value"
import { Section } from "./common"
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
}

export function featureDraft(catalogue: Catalogue, initial: readonly FeatureUse[] = [], changed?: () => void): FeatureDraft {
  let next = 0
  const values = new Map<number, Record<string, unknown>>()
  const [entries, setEntries] = createSignal<Entry[]>(
    initial.map((u) => {
      const key = next++
      values.set(key, fromValueMap(u.config))
      return { key, feature: u.feature }
    }),
  )
  const has = (feature: string) => entries().some((e) => e.feature === feature)
  return {
    entries,
    config: (key) => values.get(key),
    setConfig: (key, v) => {
      values.set(key, v)
      changed?.()
    },
    has,
    add(feature) {
      const out: string[] = []
      const chosen = new Set(entries().map((e) => e.feature))
      const visit = (f: string, seen: Set<string>) => {
        if (chosen.has(f) || seen.has(f)) return
        seen.add(f)
        for (const r of catalogue.features.find((x) => x.feature === f)?.requires ?? []) visit(r, seen)
        chosen.add(f)
        out.push(f)
      }
      visit(feature, new Set())
      if (!out.length) return out
      setEntries([
        ...entries(),
        ...out.map((f) => {
          const key = next++
          values.set(key, {})
          return { key, feature: f }
        }),
      ])
      changed?.()
      return out
    },
    remove(key) {
      setEntries(entries().filter((e) => e.key !== key))
      values.delete(key)
      changed?.()
    },
    move(i, by) {
      const l = [...entries()]
      const j = i + by
      if (j < 0 || j >= l.length) return
      ;[l[i], l[j]] = [l[j]!, l[i]!]
      setEntries(l)
      changed?.()
    },
    uses: () => entries().map((e) => ({ feature: e.feature, config: toValueMap(values.get(e.key) ?? {}) })),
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

/** The chosen features with their settings, then the ones that can be added. */
export function FeaturePicker(p: FeaturePickerProps) {
  const [query, setQuery] = createSignal("")
  const forms = new Map<string, FormSchema | undefined>()
  const formFor = (feature: string) => {
    if (!forms.has(feature)) forms.set(feature, featureForm(p.catalogue, p.plugins, feature))
    return forms.get(feature)
  }
  const info = (feature: string) => p.catalogue.features.find((f) => f.feature === feature)
  const label = (feature: string) => info(feature)?.label ?? feature
  const pluginLabel = (id: string) => p.plugins.find((x) => x.id === id)?.label ?? id
  const neededBy = (feature: string) =>
    p.draft
      .entries()
      .filter((e) => info(e.feature)?.requires.includes(feature))
      .map((e) => label(e.feature))
  const missing = (feature: string) => (info(feature)?.requires ?? []).filter((r) => !p.draft.has(r))
  const forType = createMemo(() => p.catalogue.features.filter((f) => f.types.includes(p.type)))
  const available = createMemo(() => {
    const q = query().trim().toLowerCase()
    return forType().filter((f) => matches(f, pluginLabel(f.plugin), q))
  })
  const elsewhere = () => p.catalogue.features.length - forType().length
  const at = (i: number) => problemsAt(p.problems ?? [], ["features", String(i), "config"]).byField
  const featureProblem = (i: number) =>
    (p.problems ?? []).find((x) => x.path[0] === "features" && x.path[1] === String(i) && x.path[2] === "feature")?.message
  const add = (f: FeatureInfo) => p.draft.add(f.feature)
  return (
    <div class="rk-features" style={{ display: "flex", "flex-direction": "column", gap: "16px" }}>
      <Show when={p.draft.entries().length} fallback={<div class="sp-muted">No features yet: add them from the list below.</div>}>
        <For each={p.draft.entries()}>
          {(e, i) => {
            const form = formFor(e.feature)
            const needs = () => info(e.feature)?.requires ?? []
            const by = () => neededBy(e.feature)
            return (
              <Section
                title={label(e.feature)}
                sub={
                  <>
                    {pluginLabel(info(e.feature)?.plugin ?? e.feature.split("/")[0]!)}
                    <Show when={needs().length}> · needs {needs().map(label).join(", ")}</Show>
                    <Show when={by().length}> · needed by {by().join(", ")}</Show>
                  </>
                }
                end={
                  <>
                    <IconButton
                      icon="arrow-up"
                      label={`Move ${label(e.feature)} up`}
                      size="sm"
                      disabled={i() === 0}
                      onClick={() => p.draft.move(i(), -1)}
                    />
                    <IconButton
                      icon="x"
                      label={`Remove ${label(e.feature)}`}
                      size="sm"
                      disabled={by().length > 0}
                      onClick={() => p.draft.remove(e.key)}
                    />
                  </>
                }
              >
                <Show when={featureProblem(i())}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
                <Show when={missing(e.feature).length}>
                  <Callout tone="warn">It needs {missing(e.feature).map(label).join(", ")} before it.</Callout>
                </Show>
                <Show
                  when={form}
                  fallback={
                    <div class="sp-muted">
                      <Show when={info(e.feature)} fallback={<Badge tone="warn">not installed</Badge>}>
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
              </Section>
            )
          }}
        </For>
      </Show>
      <Section
        title="Add features"
        sub={`What the installed plugins offer a ${p.type}${elsewhere() > 0 ? `; ${elsewhere()} more are for other host types` : ""}`}
      >
        <input
          class="sp-input"
          type="search"
          placeholder="Find a feature"
          aria-label="Find a feature"
          value={query()}
          onInput={(ev: InputEvent) => setQuery((ev.currentTarget as HTMLInputElement).value)}
        />
        <Show
          when={available().length}
          fallback={
            <Empty icon="search" title={query() ? "Nothing matches" : `No features for a ${p.type}`}>
              {query() ? "Try other words." : "Install a plugin that brings some."}
            </Empty>
          }
        >
          <ul class="sp-list" style={{ margin: "0", padding: "0", "list-style": "none" }}>
            <For each={available()}>
              {(f) => (
                <li class="sp-list__row">
                  <div style={{ flex: "1", "min-width": "0" }}>
                    <div style={{ "font-weight": "600" }}>
                      {f.label} <span class="sp-muted">· {pluginLabel(f.plugin)}</span>
                    </div>
                    <Show when={f.description}>
                      <div class="sp-muted">{f.description}</div>
                    </Show>
                    <Show when={f.requires.length || f.offers.length}>
                      <div class="sp-muted" style={{ "font-size": "12px" }}>
                        <Show when={f.requires.length}>Needs {f.requires.map(label).join(", ")}. </Show>
                        <Show when={f.offers.length}>Lets a nest make {f.offers.join(", ")} machines.</Show>
                      </div>
                    </Show>
                  </div>
                  <Show when={!p.draft.has(f.feature)} fallback={<Badge tone="ok">added</Badge>}>
                    <Button size="sm" icon="plus" onClick={() => add(f)}>
                      Add {f.label}
                    </Button>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </Section>
    </div>
  )
}
