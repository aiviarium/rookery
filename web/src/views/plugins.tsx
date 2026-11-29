// Plugins: the sources Rookery takes them from, the installed plugins, their settings and their webhooks.
// rookery.plugins is phase 4's facet; the screens are written against interfaces/rookery.plugins.sparrow and
// say so when a server does not offer it yet.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Dialog, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, Show } from "solid-js"
import type { JobRef, PluginInfo, PluginSource, Setting, Webhook } from "../api"
import { ago, argumentFields, when } from "../format"
import { load } from "../load"
import { fromValue, show, toValue } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"

const stateTone = (s: PluginInfo["state"]) =>
  s === "active" ? "ok" : s === "failed" ? "danger" : s === "installing" ? "info" : "neutral"

export function pluginsPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Plugins() {
    if (!ctx.api.has("rookery.plugins")) return <Missing facet="rookery.plugins" what="Plugins" />
    const sources = load(() => ctx.api.plugins.sources())
    const plugins = load(() => ctx.api.plugins.list())
    const act = useAction(ctx)
    const [adding, setAdding] = createSignal(false)
    const [installing, setInstalling] = createSignal<PluginSource>()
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
        body: "Its facets and provisioners go away. What it made on hosts stays.",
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
                      void act.run("Accepting", async () => {
                        started(`Updating to ${s.latest?.slice(0, 12)}`, await ctx.api.plugins.accept(s.id, s.latest ?? ""))
                        await reload()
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
                    key: "provisioners",
                    title: "Provides",
                    value: (p: PluginInfo) => [...p.provisioners, ...p.features].join(", "),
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
                submit="Install"
                onSubmit={async (v) => {
                  const chosen = Array.isArray(v.plugins) ? (v.plugins as string[]) : [String(v.plugins)]
                  started(`Installing ${chosen.join(", ")}`, await ctx.api.plugins.install(s().id, chosen))
                  setInstalling(undefined)
                  await plugins.reload()
                }}
              />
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
      for (const s of list) if (s.value) out[s.key] = fromValue(s.value)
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
                      { label: "Provisioners", value: x().provisioners.join(", ") || "none" },
                      { label: "Installed", value: when(x().installedAt) },
                    ]}
                  />
                </Section>
              )}
            </Show>
          )}
        </Loading>
        <Section title="Settings" sub={<span class="sp-mono">{id}</span>}>
          <Loading data={settings} what="the settings">
            {(list) => (
              <Show when={list.length} fallback={<div class="sp-muted">It has no settings.</div>}>
                <Form
                  fields={argumentFields(list.map((s) => ({ ...s.declaration, name: s.key })))}
                  value={current(list)}
                  submit="Save"
                  onSubmit={async (v) => {
                    const was = current(list)
                    for (const s of list) {
                      const x = v[s.key]
                      if (show(x) === show(was[s.key])) continue
                      if (x === undefined || x === "") await ctx.api.settings.reset(id, s.key)
                      else await ctx.api.settings.set(id, s.key, toValue(s.declaration.kind === "number" ? Number(x) : x))
                    }
                    ctx.ui.toast({ title: "Saved", tone: "ok" })
                    await settings.reload()
                  }}
                />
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
