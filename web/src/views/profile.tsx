// A host's profile: its type and the features it applies, chosen with the feature picker (features.tsx), each
// with a value of the feature's config type. Save is the one primary action: it asks rookery.profiles to check the
// draft, stores it as a new revision when it is valid, then offers to apply it. Checking without saving and applying
// the saved revision again are in the section's menu.

import type { FieldSpec } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, Control, Dialog, Field, Menu } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { Catalogue, HostType, JobRef, PluginInfo, Problem, Profile, ProfileDraft } from "../api"
import { atLeast, jobDone } from "../format"
import { load } from "../load"
import { type Ctx, kinds, Loading, Missing, Page, Section, jobStarted as started, useAction } from "./common"
import { FeaturePicker, featureDraft } from "./features"
import { followJob, JobProgress } from "./flows"
import { HOST_TYPE_LABEL, HOST_TYPE_TEXT, HOST_TYPES } from "./hosttypes"

const TYPES = HOST_TYPES.map((x) => ({ value: x, label: HOST_TYPE_LABEL[x] }))

/**
 * Applying the saved revision: first the offer (Apply now or Later), then the job, followed until it ends.
 * again says it re-runs a revision already applied rather than one just saved.
 */
function ApplyDialog(p: { ctx: Ctx; host: string; revision: number; again: boolean; onClose: () => void }) {
  const k = kinds(p.ctx.ns)
  const act = useAction(p.ctx)
  const job = followJob(p.ctx)
  const [started_, setStarted] = createSignal<JobRef>()
  const apply = () =>
    act.run("Applying", async () => {
      const j = await p.ctx.api.hosts.apply(p.host)
      setStarted(j)
      job.start(j.id)
    })
  const running = () => {
    const j = job.state()?.job
    return !!started_() && !(j && jobDone(j.state))
  }
  const close = () => {
    const j = started_()
    if (j && running()) started(p.ctx, "Applying the profile", j)
    p.onClose()
  }
  const title = () => {
    const j = job.state()?.job
    if (!started_()) return p.again ? `Apply revision ${p.revision} again?` : `Saved revision ${p.revision}. Apply it now?`
    if (!j || !jobDone(j.state)) return `Applying revision ${p.revision}`
    return j.state === "succeeded" ? `Revision ${p.revision} is applied` : `Revision ${p.revision} was not applied`
  }
  return (
    <Dialog
      open
      size={started_() ? "md" : "sm"}
      title={title()}
      onClose={close}
      footer={
        <Show
          when={started_()}
          fallback={
            <>
              <Button onClick={close}>Later</Button>
              <Button variant="primary" busy={act.busy()} onClick={() => void apply()}>
                Apply now
              </Button>
            </>
          }
        >
          {(j) => (
            <>
              <Button onClick={() => p.ctx.ui.nav.open({ kind: k.job, id: j().id, label: j().kind })}>Open the job</Button>
              <Button variant="primary" onClick={close}>
                Close
              </Button>
            </>
          )}
        </Show>
      }
    >
      <Show
        when={started_()}
        fallback={
          <p class="sp-muted">
            {p.again
              ? "It runs the saved profile on the host once more, as a job."
              : "Applying changes the host to match the profile, as a job. Later keeps it saved; apply it from the menu."}
          </p>
        }
      >
        <JobProgress job={job.state()} />
      </Show>
    </Dialog>
  )
}

/** The editor, once the profile, the catalogue and the plugins are loaded. */
function Editor(p: { ctx: Ctx; host: string; profile: Profile; catalogue: Catalogue; plugins: PluginInfo[]; level?: string }) {
  const act = useAction(p.ctx)
  const [base, setBase] = createSignal(p.profile.revision)
  const [type, setType] = createSignal<HostType>(p.profile.type)
  const [problems, setProblems] = createSignal<Problem[]>()
  const [dirty, setDirty] = createSignal(false)
  const [offer, setOffer] = createSignal<{ revision: number; again: boolean }>()
  const changed = () => {
    setProblems(undefined)
    setDirty(true)
  }
  const features = featureDraft(p.catalogue, p.profile.features, changed)
  const draft = (): ProfileDraft => ({ type: type(), features: features.uses(), settings: p.profile.settings })
  const check = () =>
    act.run("Checking", async () => {
      setProblems(await p.ctx.api.profiles.check(draft(), p.host))
    })
  const save = () =>
    act.run("Saving the profile", async () => {
      const d = draft()
      const found = await p.ctx.api.profiles.check(d, p.host)
      if (found.length) {
        setProblems(found)
        return
      }
      const saved = await p.ctx.api.profiles.put(p.host, base(), d)
      setBase(saved.revision)
      setProblems(undefined)
      setDirty(false)
      setOffer({ revision: saved.revision, again: false })
    })
  const general = () => (problems() ?? []).filter((x) => x.path[0] !== "features" || x.path.length < 2)
  const manage = () => atLeast(p.level as never, "manage")
  const typeSpec: FieldSpec = { key: "type", kind: "enum", segmented: true, required: true, options: TYPES }
  return (
    <>
      <Section
        title="Profile"
        sub={`Revision ${base()}`}
        end={
          <>
            <Show when={dirty()}>
              <span class="sp-muted">Unsaved changes</span>
              <Button size="sm" variant="primary" busy={act.busy()} disabled={!manage()} onClick={() => void save()}>
                Save
              </Button>
            </Show>
            <Menu
              label="Profile actions"
              items={[
                { label: "Check", icon: "check", disabled: act.busy(), run: () => void check() },
                {
                  label: "Apply again",
                  icon: "refresh",
                  disabled: !manage() || base() === 0,
                  run: () => setOffer({ revision: base(), again: true }),
                },
              ]}
            />
          </>
        }
      >
        <Field label="Type" for="profile-type" help={HOST_TYPE_TEXT[type()]}>
          <Control
            id="profile-type"
            spec={typeSpec}
            value={type()}
            onChange={(v) => {
              setType(v as HostType)
              features.recommend(v as HostType)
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
      <Show when={offer()} keyed>
        {(o) => (
          <ApplyDialog ctx={p.ctx} host={p.host} revision={o.revision} again={o.again} onClose={() => setOffer(undefined)} />
        )}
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
