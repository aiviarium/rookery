// A host's profile: its type and the features it applies, each a value of the feature's config type as the
// installed plugin's stored definition has it, drawn by SchemaForm. Check asks rookery.profiles what is wrong
// with the draft; save stores it as a new revision, and apply runs it on the host.

import type { FieldSpec } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Control, Dialog, Field, Form, IconButton } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { Catalogue, HostType, PluginInfo, Problem, Profile, ProfileDraft } from "../api"
import { atLeast } from "../format"
import { load } from "../load"
import { decodeFacet, type FormSchema, formOf, problemsAt } from "../schema"
import { fromValueMap, toValueMap } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
import { SchemaForm } from "./schemaform"

/** The form of a feature's config, from its plugin's stored definition, or undefined when there is none. */
export function featureForm(plugins: readonly PluginInfo[], feature: string): FormSchema | undefined {
  const [plugin, id] = feature.split("/")
  const def = plugins.find((p) => p.id === plugin)?.definition.features.find((f) => f.id === id)
  if (!def?.facet?.length) return undefined
  try {
    return formOf(decodeFacet(def.facet), "Config")
  } catch {
    return undefined
  }
}

interface Entry {
  key: number
  feature: string
}

const TYPES: { value: HostType; label: string }[] = [
  { value: "managed", label: "Managed" },
  { value: "node", label: "Node" },
  { value: "workstation", label: "Workstation" },
]

/** The editor, once the profile, the catalogue and the plugins are loaded. */
function Editor(p: { ctx: Ctx; host: string; profile: Profile; catalogue: Catalogue; plugins: PluginInfo[]; level?: string }) {
  const k = kinds(p.ctx.ns)
  const act = useAction(p.ctx)
  let next = 0
  const [base, setBase] = createSignal(p.profile.revision)
  const [type, setType] = createSignal<HostType>(p.profile.type)
  const values = new Map<number, Record<string, unknown>>()
  const [entries, setEntries] = createSignal<Entry[]>(
    p.profile.features.map((u) => {
      const key = next++
      values.set(key, fromValueMap(u.arguments))
      return { key, feature: u.feature }
    }),
  )
  const [problems, setProblems] = createSignal<Problem[]>()
  const [adding, setAdding] = createSignal(false)
  const forms = new Map<string, FormSchema | undefined>()
  const formFor = (feature: string) => {
    if (!forms.has(feature)) forms.set(feature, featureForm(p.plugins, feature))
    return forms.get(feature)
  }
  const info = (feature: string) => p.catalogue.features.find((f) => f.feature === feature)
  const changed = () => setProblems(undefined)
  const draft = (): ProfileDraft => ({
    type: type(),
    features: entries().map((e) => ({ feature: e.feature, arguments: toValueMap(values.get(e.key) ?? {}) })),
    settings: p.profile.settings,
  })
  const move = (i: number, by: number) => {
    const l = [...entries()]
    const j = i + by
    if (j < 0 || j >= l.length) return
    ;[l[i], l[j]] = [l[j]!, l[i]!]
    setEntries(l)
    changed()
  }
  const remove = (key: number) => {
    setEntries(entries().filter((e) => e.key !== key))
    values.delete(key)
    changed()
  }
  const check = () =>
    act.run("Checking", async () => {
      setProblems(await p.ctx.api.profiles.check(draft(), p.host))
    })
  const save = () =>
    act.run("Saving the profile", async () => {
      const saved = await p.ctx.api.profiles.put(p.host, base(), draft())
      setBase(saved.revision)
      setProblems([])
      p.ctx.ui.toast({ title: `Saved revision ${saved.revision}`, description: "Apply it to change the host.", tone: "ok" })
    })
  const apply = () =>
    act.run("Applying", async () => {
      const j = await p.ctx.api.hosts.apply(p.host)
      p.ctx.ui.toast({
        title: "Applying the profile",
        description: "It runs as a job.",
        tone: "info",
        action: { label: "Follow", run: () => p.ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
      })
    })
  const general = () => (problems() ?? []).filter((x) => x.path[0] !== "features" || x.path.length < 2)
  const at = (i: number) => problemsAt(problems() ?? [], ["features", String(i), "arguments"])
  const featureProblem = (i: number) =>
    (problems() ?? []).find((x) => x.path[0] === "features" && x.path[1] === String(i) && x.path[2] === "feature")?.message
  const manage = () => atLeast(p.level as never, "manage")
  const typeSpec: FieldSpec = { key: "type", kind: "enum", segmented: true, required: true, options: TYPES }
  const addable = () =>
    p.catalogue.features.filter((f) => f.types.includes(type()) && !entries().some((e) => e.feature === f.feature))
  return (
    <>
      <Section
        title="Profile"
        sub={`Revision ${base()}: what an apply makes of this host`}
        end={
          <>
            <Button size="sm" busy={act.busy()} onClick={() => void check()}>
              Check
            </Button>
            <Button size="sm" variant="primary" busy={act.busy()} disabled={!manage()} onClick={() => void save()}>
              Save
            </Button>
            <Button size="sm" busy={act.busy()} disabled={!manage() || base() === 0} onClick={() => void apply()}>
              Apply
            </Button>
          </>
        }
      >
        <Field label="Type" for="profile-type" help="Managed hosts take no features; nodes and workstations do.">
          <Control
            id="profile-type"
            spec={typeSpec}
            value={type()}
            onChange={(v) => {
              setType(v as HostType)
              changed()
            }}
          />
        </Field>
        <Show when={problems()}>
          {(list) => (
            <Show when={list().length} fallback={<Callout tone="ok">The profile is valid.</Callout>}>
              <Callout tone="danger" title={`${list().length} problem${list().length === 1 ? "" : "s"}`}>
                <For each={general()}>{(x) => <div>{x.message}</div>}</For>
              </Callout>
            </Show>
          )}
        </Show>
      </Section>
      <For each={entries()}>
        {(e, i) => {
          const form = formFor(e.feature)
          return (
            <Section
              title={info(e.feature)?.label ?? e.feature}
              sub={<span class="sp-mono">{e.feature}</span>}
              end={
                <>
                  <IconButton icon="arrow-up" label={`Move ${e.feature} up`} size="sm" onClick={() => move(i(), -1)} />
                  <IconButton icon="x" label={`Remove ${e.feature}`} size="sm" onClick={() => remove(e.key)} />
                </>
              }
            >
              <Show when={featureProblem(i())}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
              <Show
                when={form}
                fallback={
                  <div class="sp-muted">
                    No installed plugin defines its config; its values stay as they are. <Badge tone="warn">not installed</Badge>
                  </div>
                }
              >
                {(f) => (
                  <SchemaForm
                    schema={f()}
                    value={values.get(e.key)}
                    problems={at(i()).byField}
                    onChange={(v) => {
                      values.set(e.key, v)
                      changed()
                    }}
                  />
                )}
              </Show>
            </Section>
          )
        }}
      </For>
      <div>
        <Button icon="plus" disabled={!addable().length} onClick={() => setAdding(true)}>
          Add a feature
        </Button>
      </div>
      <Dialog open={adding()} onClose={() => setAdding(false)} title="Add a feature" description={`For a ${type()} host`}>
        <Form
          fields={[
            {
              key: "feature",
              kind: "enum",
              title: "Feature",
              required: true,
              options: addable().map((f) => ({ value: f.feature, label: `${f.label} (${f.feature})` })),
            },
          ]}
          value={{ feature: addable()[0]?.feature }}
          submit="Add"
          onSubmit={(v) => {
            const feature = String(v.feature)
            const key = next++
            values.set(key, {})
            setEntries([...entries(), { key, feature }])
            setAdding(false)
            changed()
          }}
        />
      </Dialog>
    </>
  )
}

export function profileView(ctx: Ctx) {
  return function HostProfile(p: { target: { id: string } }) {
    const id = p.target.id
    if (!ctx.api.has("rookery.profiles")) return <Missing facet="rookery.profiles" what="Profiles" />
    const data = load(async () => {
      const [profile, catalogue, plugins, host] = await Promise.all([
        ctx.api.profiles.get(id),
        ctx.api.profiles.catalogue(),
        ctx.api.has("rookery.plugins") ? ctx.api.plugins.list() : Promise.resolve([] as PluginInfo[]),
        ctx.api.hosts.get(id),
      ])
      return { profile, catalogue, plugins, level: host.level }
    })
    return (
      <Page label="Host profile">
        <Loading data={data} what="the profile">
          {(d) => <Editor ctx={ctx} host={id} profile={d.profile} catalogue={d.catalogue} plugins={d.plugins} level={d.level} />}
        </Loading>
      </Page>
    )
  }
}
