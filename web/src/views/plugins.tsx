// Plugins: the sources Rookery takes them from, the installed plugins, their settings and their webhooks.
// The screens are written against interfaces/rookery.plugins.sparrow and
// say so when a server does not offer it yet.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import {
  Badge,
  Button,
  Callout,
  Control,
  createSteps,
  Dialog,
  Empty,
  Field,
  Flow,
  Form,
  Props,
  Table,
} from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, Show, Switch } from "solid-js"
import type { JobRef, PluginDefinition, PluginInfo, PluginReview, PluginSource, Setting, Webhook } from "../api"
import { ago, jobDone, when } from "../format"
import { load } from "../load"
import { describe } from "../rpc"
import { decodeFacet, type FormSchema, formOf } from "../schema"
import { fromValue, show, toValue } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
import { Definition, Permissions } from "./definition"
import { followJob, JobProgress } from "./flows"
import { SchemaForm } from "./schemaform"

const stateTone = (s: PluginInfo["state"]) =>
  s === "active" ? "ok" : s === "failed" ? "danger" : s === "installing" ? "info" : "neutral"

/** What a definition provides: its features and the provisioner types they offer, as plugin/name. */
const provides = (id: string, d: PluginDefinition) => [
  ...d.features.map((f) => `${id}/${f.id}`),
  ...d.features.flatMap((f) => f.offers.map((o) => `${id}/${o.type}`)),
]

/** A plugin's review: its manifest's identity and permissions with what its definition contributes. */
function Review(p: { r: PluginReview }) {
  const r = p.r
  return (
    <div class="sp-stack">
      <strong>
        {r.label} {r.version}
        {r.installed ? ` (installed: ${r.installed})` : ""}
      </strong>
      <Show when={r.description}>
        <p>{r.description}</p>
      </Show>
      <Show when={r.refused}>{(why) => <Callout tone="danger">{why()}</Callout>}</Show>
      <Props
        items={[
          {
            label: "Requires",
            value:
              Object.entries(r.requires)
                .map(([k, v]) => `${k} ${v}`)
                .join(", ") || "nothing",
          },
          { label: "License", value: r.license ?? "not given" },
          { label: "Signed by", value: r.signer ?? "not signed" },
        ]}
      />
      <div class="sp-section__title">What it may do</div>
      <Permissions permissions={r.permissions} />
      <div class="sp-section__title">What it brings</div>
      <Definition plugin={r.plugin} definition={r.definition} />
    </div>
  )
}

/** The form of a plugin's settings, from the struct its definition names, or undefined. */
export function settingsForm(d: PluginDefinition): FormSchema | undefined {
  if (!d.settings || !d.types?.length) return undefined
  try {
    return formOf(decodeFacet(d.types), d.settings)
  } catch {
    return undefined
  }
}

type InstallStep = "plugins" | "review" | "progress"

/** What the install flow works on: a source, and for accepting a newer commit, that commit and its plugins. */
export interface InstallTarget {
  source: PluginSource
  /** A newer commit to accept: the review covers the plugins installed from the source. */
  commit?: string
  plugins?: string[]
}

/**
 * Installing plugins from a source, or accepting a newer commit of one, as a flow: which plugins, what each may do
 * and brings (the review Rookery accepts by digest), then the job.
 */
export function InstallFlow(p: { ctx: Ctx; target: InstallTarget; onClose: () => void; onDone: () => void }) {
  const k = kinds(p.ctx.ns)
  const accepting = () => !!p.target.commit
  const [chosen, setChosen] = createSignal<string[]>()
  const [reviews, setReviews] = createSignal<PluginReview[]>()
  const [jobRef, setJobRef] = createSignal<JobRef>()
  const job = followJob(p.ctx)
  const steps = createMemo<InstallStep[]>(() => (accepting() ? ["review", "progress"] : ["plugins", "review", "progress"]))
  const s = createSteps<InstallStep>({
    steps,
    label: (x) => ({ plugins: "Plugins", review: "Review", progress: accepting() ? "Updating" : "Installing" })[x],
    final: ["progress"],
    describe,
  })
  const picked = () => chosen() ?? p.target.source.plugins ?? []
  const review = async (plugins: string[]) => {
    const t = p.target
    setReviews(plugins.length ? await p.ctx.api.plugins.review(t.source.id, plugins, t.commit) : [])
  }
  // Accepting starts at the review: it is read as the flow opens.
  if (p.target.commit) queueMicrotask(() => void s.run(() => review(p.target.plugins ?? [])))
  const reset = () => {
    job.stop()
    setChosen(undefined)
    setReviews(undefined)
    setJobRef(undefined)
    s.reset()
  }
  const close = () => {
    const j = jobRef()
    const st = job.state()?.job?.state
    if (j && !(st && jobDone(st)))
      p.ctx.ui.toast({
        title: accepting() ? "Updating plugins" : "Installing plugins",
        description: "It goes on as a job.",
        tone: "info",
        action: { label: "Follow", run: () => p.ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
      })
    const done = !!j
    reset()
    p.onClose()
    if (done) p.onDone()
  }
  const toReview = () =>
    s.next(async () => {
      if (!picked().length) throw new Error("Choose a plugin.")
      await review(picked())
    })
  const install = () =>
    s.run(async () => {
      const t = p.target
      const accepted = (reviews() ?? []).map((r) => ({ plugin: r.plugin, digest: r.digest }))
      const j = t.commit
        ? await p.ctx.api.plugins.accept(t.source.id, t.commit, accepted)
        : await p.ctx.api.plugins.install(t.source.id, accepted)
      setJobRef(j)
      s.go("progress")
      job.start(j.id)
    })
  const refused = () => (reviews() ?? []).some((r) => r.refused)
  const heading = () => {
    switch (s.step()) {
      case "plugins":
        return "Which plugins?"
      case "review":
        return accepting() ? `Accept ${p.target.commit?.slice(0, 12) ?? ""}?` : "Install them?"
      case "progress": {
        const st = job.state()?.job?.state
        if (!st || !jobDone(st)) return accepting() ? "Updating" : "Installing"
        return st === "succeeded" ? (accepting() ? "Updated" : "Installed") : "It did not work"
      }
    }
  }
  return (
    <Flow
      open
      onClose={close}
      title={accepting() ? "Accept the newer commit" : "Install plugins"}
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      description={
        s.is("plugins")
          ? `From ${p.target.source.location ?? ""}.`
          : s.is("review")
            ? "What Rookery accepts: each plugin's permissions and what its definition contributes."
            : "It runs as a job; you can close this and follow it from Jobs."
      }
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      size="lg"
      footer={
        <Switch>
          <Match when={s.is("plugins")}>
            <Button variant="primary" busy={s.busy()} onClick={() => void toReview()}>
              Review
            </Button>
          </Match>
          <Match when={s.is("review")}>
            <Button variant="primary" busy={s.busy()} disabled={!reviews() || refused()} onClick={() => void install()}>
              {accepting() ? "Accept" : "Install"}
            </Button>
          </Match>
          <Match when={s.is("progress") && jobRef()}>
            <Button
              onClick={() => {
                const j = jobRef()!
                close()
                p.ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind })
              }}
            >
              Open the job
            </Button>
          </Match>
        </Switch>
      }
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.is("plugins")}>
          <For each={p.target.source.plugins ?? []}>
            {(id) => (
              <Field label={id} for={`install-${id}`} inline>
                <Control
                  id={`install-${id}`}
                  spec={{ key: id, kind: "boolean", title: id }}
                  value={picked().includes(id)}
                  onChange={(v) => setChosen(v === true ? [...picked(), id] : picked().filter((x) => x !== id))}
                />
              </Field>
            )}
          </For>
        </Match>
        <Match when={s.is("review")}>
          <Show when={reviews()} fallback={<div class="sp-muted">Reviewing…</div>}>
            {(rs) => (
              <div class="sp-stack">
                <For each={rs()}>{(r) => <Review r={r} />}</For>
                <Show when={!rs().length}>
                  <div class="sp-muted">No plugin is installed from this source; the source moves on its own.</div>
                </Show>
              </div>
            )}
          </Show>
        </Match>
        <Match when={s.is("progress")}>
          <JobProgress job={job.state()} />
        </Match>
      </Switch>
    </Flow>
  )
}

export function pluginsPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Plugins() {
    if (!ctx.api.has("rookery.plugins")) return <Missing facet="rookery.plugins" what="Plugins" />
    const sources = load(() => ctx.api.plugins.sources())
    const plugins = load(() => ctx.api.plugins.list())
    const act = useAction(ctx)
    const [adding, setAdding] = createSignal(false)
    const [installing, setInstalling] = createSignal<InstallTarget>()
    const started = (what: string, j: JobRef) =>
      ctx.ui.toast({
        title: what,
        description: "It runs as a job.",
        tone: "info",
        action: { label: "Follow", run: () => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
      })
    const reload = async () => {
      await sources.reload()
      await plugins.reload()
    }
    const removeSource = async (s: PluginSource) => {
      const ok = await ctx.ui.confirm({
        title: `Remove the source ${s.location}?`,
        body: "Rookery stops following it. Uninstall its plugins first.",
        confirm: "Remove",
        danger: true,
      })
      if (ok)
        await act.run("Removing the source", async () => {
          await ctx.api.plugins.removeSource(s.id)
          await reload()
        })
    }
    const trust = async (s: PluginSource) => {
      const text = await ctx.ui.prompt<string>({
        title: `Keys ${s.location} trusts`,
        body: "One ed25519:<base64> key a line. With any, only plugins one of them signed install from it; with none, any plugin someone reviewed does.",
        field: { key: "keys", kind: "longtext", title: "Keys", mono: true },
        value: (s.keys ?? []).join("\n"),
        confirm: "Save",
      })
      if (text === undefined) return
      const keys = text
        .split(/\s+/)
        .map((k) => k.trim())
        .filter(Boolean)
      await act.run(
        "Saving the keys",
        async () => {
          await ctx.api.plugins.trust(s.id, keys)
          await sources.reload()
        },
        keys.length ? "Only signed plugins install from it now" : "It trusts no keys",
      )
    }
    const uninstall = async (p: PluginInfo) => {
      const ok = await ctx.ui.confirm({
        title: `Uninstall ${p.label}?`,
        body: "Its facets and provisioners go away. What it made on hosts stays. Rookery refuses while a profile lists one of its features.",
        confirm: "Uninstall",
        danger: true,
      })
      if (ok)
        await act.run("Uninstalling", async () => {
          started(`Uninstalling ${p.label}`, await ctx.api.plugins.uninstall(p.id))
          await plugins.reload()
        })
    }
    return (
      <Page label="Plugins">
        <Section
          title="Sources"
          sub="Where plugins come from: built in, a folder, or a git repository at a commit you accept"
          end={
            <>
              <Button
                size="sm"
                icon="refresh"
                busy={act.busy()}
                onClick={() =>
                  void act.run("Checking", async () => started("Checking every source", await ctx.api.plugins.check()))
                }
              >
                Check all
              </Button>
              <Button size="sm" variant="primary" icon="plus" onClick={() => setAdding(true)}>
                Add a source
              </Button>
            </>
          }
        >
          <Loading data={sources} what="the sources">
            {(list) => (
              <Table
                rows={list}
                key={(s: PluginSource) => s.id}
                columns={[
                  { key: "location", title: "Source", render: (s: PluginSource) => <span class="sp-mono">{s.location}</span> },
                  { key: "kind", title: "Kind" },
                  { key: "commit", title: "At", value: (s: PluginSource) => (s.commit ? s.commit.slice(0, 12) : "") },
                  {
                    key: "latest",
                    title: "Newer",
                    render: (s: PluginSource) =>
                      s.latest && s.latest !== s.commit ? <Badge tone="info">{s.latest.slice(0, 12)}</Badge> : <span />,
                  },
                  { key: "plugins", title: "Plugins", value: (s: PluginSource) => s.plugins.join(", ") },
                  {
                    key: "problem",
                    title: "",
                    render: (s: PluginSource) => (s.problem ? <Badge tone="danger">{s.problem.message}</Badge> : <span />),
                  },
                ]}
                menu={(s: PluginSource) => [
                  { label: "Install plugins", disabled: !s.plugins.length, run: () => setInstalling({ source: s }) },
                  {
                    label: "Check for changes",
                    run: () =>
                      void act.run("Checking", async () => started(`Checking ${s.location}`, await ctx.api.plugins.check(s.id))),
                  },
                  {
                    label: "Accept the newer commit",
                    disabled: !s.latest || s.latest === s.commit,
                    run: () =>
                      setInstalling({
                        source: s,
                        commit: s.latest,
                        plugins: (plugins.value() ?? []).filter((p) => p.source === s.id).map((p) => p.id),
                      }),
                  },
                  { label: "Trusted keys", disabled: s.kind === "builtin", run: () => void trust(s) },
                  { label: "Remove", danger: true, disabled: s.kind === "builtin", run: () => void removeSource(s) },
                ]}
                empty={<Empty title="No sources">Add a git repository or a folder that holds plugins.</Empty>}
              />
            )}
          </Loading>
        </Section>
        <Section title="Installed" sub="Open one for its settings and webhooks">
          <Loading data={plugins} what="the plugins">
            {(list) => (
              <Table
                rows={list}
                key={(p: PluginInfo) => p.id}
                onOpen={(p: PluginInfo) => ctx.ui.nav.open({ kind: k.plugin, id: p.id, label: p.label })}
                columns={[
                  { key: "label", title: "Plugin", sortable: true },
                  { key: "version", title: "Version" },
                  { key: "state", title: "State", render: (p: PluginInfo) => <Badge tone={stateTone(p.state)}>{p.state}</Badge> },
                  {
                    key: "provides",
                    title: "Provides",
                    value: (p: PluginInfo) => provides(p.id, p.definition).join(", "),
                  },
                  { key: "updatedAt", title: "Updated", value: (p: PluginInfo) => ago(p.updatedAt) },
                ]}
                menu={(p: PluginInfo) => [
                  { label: "Settings", run: () => ctx.ui.nav.open({ kind: k.plugin, id: p.id, label: p.label }) },
                  {
                    label: p.state === "disabled" ? "Enable" : "Disable",
                    disabled: p.state === "installing",
                    run: () =>
                      void act.run(p.state === "disabled" ? "Enabling" : "Disabling", async () => {
                        await ctx.api.plugins.setEnabled(p.id, p.state === "disabled")
                        await plugins.reload()
                      }),
                  },
                  { label: "Uninstall", danger: true, run: () => void uninstall(p) },
                ]}
                empty={<Empty title="No plugins installed">Install some from a source.</Empty>}
              />
            )}
          </Loading>
        </Section>
        <Dialog open={adding()} onClose={() => setAdding(false)} title="Add a source">
          <Form
            fields={[
              {
                key: "kind",
                kind: "enum",
                title: "Kind",
                required: true,
                segmented: true,
                options: [
                  { value: "git", label: "Git repository" },
                  { value: "folder", label: "Folder on the server" },
                ],
              },
              {
                key: "location",
                kind: "text",
                title: "Where",
                required: true,
                mono: true,
                placeholder: "https://… or /srv/plugins",
              },
              { key: "ref", kind: "text", title: "Branch or tag (git)", mono: true },
            ]}
            value={{ kind: "git" }}
            submit="Add"
            onSubmit={async (v) => {
              const r = await ctx.api.plugins.addSource(
                v.kind as "git" | "folder",
                String(v.location).trim(),
                v.ref ? String(v.ref).trim() : undefined,
              )
              setAdding(false)
              started("Reading the source", r.job)
              await sources.reload()
            }}
          />
        </Dialog>
        <Show when={installing()} keyed>
          {(t) => <InstallFlow ctx={ctx} target={t} onClose={() => setInstalling(undefined)} onDone={() => void reload()} />}
        </Show>
      </Page>
    )
  }
}

/** A plugin: what it is, its settings from rookery.settings under its namespace, and its webhooks. */
export function pluginView(ctx: Ctx) {
  return function PluginView(p: { target: Ref }) {
    const id = p.target.id
    const info = load(async () => (await ctx.api.plugins.list()).find((x) => x.id === id))
    const settings = load(() => (ctx.api.has("rookery.settings") ? ctx.api.settings.list(id) : Promise.resolve([] as Setting[])))
    const hooks = load(async () => (await ctx.api.plugins.webhooks()).filter((w) => w.plugin === id))
    const act = useAction(ctx)
    const [secretFor, setSecretFor] = createSignal<Webhook>()
    const current = (list: Setting[]) => {
      const out: Record<string, unknown> = {}
      // A plugin's setting is <plugin>.<field> of its definition's settings struct.
      for (const s of list) if (s.value) out[s.key.startsWith(`${id}.`) ? s.key.slice(id.length + 1) : s.key] = fromValue(s.value)
      return out
    }
    return (
      <Page label="Plugin">
        <Loading data={info} what="the plugin">
          {(pi) => (
            <Show when={pi} fallback={<Empty title="Not installed" />}>
              {(x) => (
                <Section title={x().label} sub={<Badge tone={stateTone(x().state)}>{x().state}</Badge>}>
                  <Show when={x().problem}>{(f) => <Callout tone="danger">{f().message}</Callout>}</Show>
                  <Show when={x().description}>
                    <p>{x().description}</p>
                  </Show>
                  <Props
                    items={[
                      { label: "Id", value: x().id, mono: true },
                      { label: "Version", value: x().version },
                      { label: "Commit", value: x().commit.slice(0, 12), mono: true },
                      { label: "Facets", value: x().facets.join(", ") || "none" },
                      { label: "Installed", value: when(x().installedAt) },
                    ]}
                  />
                  <div class="sp-section__title">What it may do</div>
                  <Permissions permissions={x().permissions} />
                  <div class="sp-section__title">What it brings</div>
                  <Definition plugin={x().id} definition={x().definition} />
                </Section>
              )}
            </Show>
          )}
        </Loading>
        <Section title="Settings" sub={<span class="sp-mono">{id}</span>}>
          <Loading data={settings} what="the settings">
            {(list) => (
              <Show
                when={info.value() && settingsForm(info.value()!.definition)}
                fallback={<div class="sp-muted">It has no settings.</div>}
              >
                {(form) => (
                  <SchemaForm
                    schema={form()}
                    value={current(list)}
                    submit="Save"
                    onSubmit={async (v) => {
                      const was = current(list)
                      for (const f of form().fields) {
                        const x = v[f.key]
                        if (show(x) === show(was[f.key])) continue
                        if (x === undefined || x === "") await ctx.api.settings.reset(id, `${id}.${f.key}`)
                        else await ctx.api.settings.set(id, `${id}.${f.key}`, toValue(x))
                      }
                      ctx.ui.toast({ title: "Saved", tone: "ok" })
                      await settings.reload()
                    }}
                  />
                )}
              </Show>
            )}
          </Loading>
        </Section>
        <Section title="Webhooks" sub="Where other services call the plugin; each needs its shared secret">
          <Loading data={hooks} what="the webhooks">
            {(list) => (
              <Table
                rows={list}
                key={(w: Webhook) => w.name}
                columns={[
                  { key: "name", title: "Webhook" },
                  { key: "path", title: "Address", render: (w: Webhook) => <span class="sp-mono">{w.path}</span> },
                  {
                    key: "ready",
                    title: "",
                    render: (w: Webhook) =>
                      w.ready ? (
                        <Badge tone="ok">ready</Badge>
                      ) : (
                        <Badge tone="warn">{w.hasSecret ? "not ready" : "needs a secret"}</Badge>
                      ),
                  },
                  {
                    key: "deliveries",
                    title: "Last call",
                    value: (w: Webhook) => (w.deliveries[0] ? `${w.deliveries[0].status}, ${ago(w.deliveries[0].at)}` : "never"),
                  },
                ]}
                menu={(w: Webhook) => [
                  { label: w.hasSecret ? "Change the secret" : "Set the secret", run: () => setSecretFor(w) },
                ]}
                empty={<Empty title="No webhooks" />}
              />
            )}
          </Loading>
        </Section>
        <Dialog open={!!secretFor()} onClose={() => setSecretFor(undefined)} title={`The secret for ${secretFor()?.name ?? ""}`}>
          <Form
            fields={[
              { key: "secret", kind: "secret", title: "Secret", required: true, help: "The one the calling service signs with" },
            ]}
            submit="Set"
            onSubmit={async (v) => {
              const w = secretFor()
              if (!w) return
              await act.run(
                "Setting the secret",
                async () => {
                  await ctx.api.plugins.setWebhookSecret(w.plugin, w.name, new TextEncoder().encode(String(v.secret)))
                  setSecretFor(undefined)
                  await hooks.reload()
                },
                "The secret is set",
              )
            }}
          />
        </Dialog>
      </Page>
    )
  }
}
