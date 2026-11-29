// Plugins: the sources Rookery takes them from, the installed plugins, their settings and their webhooks.
// The screens are written against interfaces/rookery.plugins.sparrow and
// say so when a server does not offer it yet.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Dialog, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { JobRef, PluginDefinition, PluginInfo, PluginReview, PluginSource, Setting, Webhook } from "../api"
import { ago, when } from "../format"
import { load } from "../load"
import { decodeFacet, type FormSchema, formOf } from "../schema"
import { fromValue, show, toValue } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
import { Definition, Permissions } from "./definition"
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

export function pluginsPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Plugins() {
    if (!ctx.api.has("rookery.plugins")) return <Missing facet="rookery.plugins" what="Plugins" />
    const sources = load(() => ctx.api.plugins.sources())
    const plugins = load(() => ctx.api.plugins.list())
    const act = useAction(ctx)
    const [adding, setAdding] = createSignal(false)
    const [installing, setInstalling] = createSignal<PluginSource>()
    // The reviews shown before an install, or before accepting a newer commit.
    const [reviewing, setReviewing] = createSignal<{ source: PluginSource; commit?: string; reviews: PluginReview[] }>()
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
                  { label: "Install plugins", disabled: !s.plugins.length, run: () => setInstalling(s) },
                  {
                    label: "Check for changes",
                    run: () =>
                      void act.run("Checking", async () => started(`Checking ${s.location}`, await ctx.api.plugins.check(s.id))),
                  },
                  {
                    label: "Accept the newer commit",
                    disabled: !s.latest || s.latest === s.commit,
                    run: () =>
                      void act.run("Reviewing", async () => {
                        const from = (plugins.value() ?? []).filter((p) => p.source === s.id).map((p) => p.id)
                        const reviews = from.length ? await ctx.api.plugins.review(s.id, from, s.latest) : []
                        setReviewing({ source: s, commit: s.latest, reviews })
                      }),
                  },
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
        <Dialog
          open={!!installing()}
          onClose={() => setInstalling(undefined)}
          title="Install plugins"
          description={installing()?.location}
        >
          <Show when={installing()}>
            {(s) => (
              <Form
                fields={[
                  {
                    key: "plugins",
                    kind: "tags",
                    title: "Plugins",
                    help: `From: ${s().plugins.join(", ")}`,
                    required: true,
                    options: s().plugins.map((p) => ({ value: p })),
                  },
                ]}
                value={{ plugins: s().plugins }}
                submit="Review"
                onSubmit={async (v) => {
                  const chosen = Array.isArray(v.plugins) ? (v.plugins as string[]) : [String(v.plugins)]
                  const reviews = await ctx.api.plugins.review(s().id, chosen)
                  setInstalling(undefined)
                  setReviewing({ source: s(), reviews })
                }}
              />
            )}
          </Show>
        </Dialog>
        <Dialog
          open={!!reviewing()}
          onClose={() => setReviewing(undefined)}
          title={reviewing()?.commit ? "Accept the newer commit" : "Install plugins"}
          description="What Rookery accepts: each plugin's permissions and what its definition contributes"
        >
          <Show when={reviewing()}>
            {(rv) => (
              <div class="sp-stack">
                <For each={rv().reviews}>{(r) => <Review r={r} />}</For>
                <Show when={!rv().reviews.length}>
                  <div class="sp-muted">No plugin is installed from this source; the source moves on its own.</div>
                </Show>
                <Button
                  variant="primary"
                  busy={act.busy()}
                  disabled={rv().reviews.some((r) => r.refused)}
                  onClick={() =>
                    void act.run(rv().commit ? "Accepting" : "Installing", async () => {
                      const { source, commit, reviews } = rv()
                      const accepted = reviews.map((r) => ({ plugin: r.plugin, digest: r.digest }))
                      if (commit)
                        started(`Updating to ${commit.slice(0, 12)}`, await ctx.api.plugins.accept(source.id, commit, accepted))
                      else
                        started(
                          `Installing ${reviews.map((r) => r.plugin).join(", ")}`,
                          await ctx.api.plugins.install(source.id, accepted),
                        )
                      setReviewing(undefined)
                      await reload()
                    })
                  }
                >
                  {rv().commit ? "Accept" : "Install"}
                </Button>
              </div>
            )}
          </Show>
        </Dialog>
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
