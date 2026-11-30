// A host's profile: its type and the features it applies, chosen with the feature picker (features.tsx), each
// with a value of the feature's config type. Check asks rookery.profiles what is wrong
// with the draft; save stores it as a new revision, and apply runs it on the host.

import type { FieldSpec } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, Control, Field } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { Catalogue, HostType, PluginInfo, Problem, Profile, ProfileDraft } from "../api"
import { atLeast } from "../format"
import { load } from "../load"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
import { FeaturePicker, featureDraft } from "./features"

const TYPES: { value: HostType; label: string }[] = [
  { value: "managed", label: "Managed" },
  { value: "nest", label: "Nest" },
  { value: "workstation", label: "Workstation" },
]

/** The editor, once the profile, the catalogue and the plugins are loaded. */
function Editor(p: { ctx: Ctx; host: string; profile: Profile; catalogue: Catalogue; plugins: PluginInfo[]; level?: string }) {
  const k = kinds(p.ctx.ns)
  const act = useAction(p.ctx)
  const [base, setBase] = createSignal(p.profile.revision)
  const [type, setType] = createSignal<HostType>(p.profile.type)
  const [problems, setProblems] = createSignal<Problem[]>()
  const changed = () => setProblems(undefined)
  const features = featureDraft(p.catalogue, p.profile.features, changed)
  const draft = (): ProfileDraft => ({ type: type(), features: features.uses(), settings: p.profile.settings })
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
  const manage = () => atLeast(p.level as never, "manage")
  const typeSpec: FieldSpec = { key: "type", kind: "enum", segmented: true, required: true, options: TYPES }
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
        <Field label="Type" for="profile-type" help="Managed hosts take no features; nests and workstations do.">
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
      <Show when={type() !== "managed" || features.entries().length}>
        <FeaturePicker draft={features} catalogue={p.catalogue} plugins={p.plugins} type={type()} problems={problems()} />
      </Show>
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
