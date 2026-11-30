// Projects: teams and the projects in them, as spaces in a tree. A space's members are its grants (inherited from
// the spaces it sits in), and its settings are the settings at its level, which the spaces in it inherit unless they
// set their own. Personal spaces are everyone's own and are not listed here.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Dialog, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, onCleanup, Show } from "solid-js"
import type { Space, SpaceKind, Tone } from "../api"
import { ago, atLeast } from "../format"
import { load } from "../load"
import { GrantsEditor } from "./access"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction, usePeople } from "./common"
import { imageByAddress } from "./images"
import { peopleSource } from "./people"
import { RichText } from "./richtext"
import { SettingsPage, spaceChain } from "./settings"

/** A space's resource, for grants: space://<hex>. */
export const spaceResource = (id: string) => `space://${id.replace(/-/g, "")}`

/** Spaces in tree order: each top-level one, then the spaces in it, with their depth. */
export function spaceTree(spaces: readonly Space[]): { space: Space; depth: number }[] {
  const ids = new Set(spaces.map((s) => s.id))
  const children = new Map<string, Space[]>()
  const top: Space[] = []
  for (const s of spaces) {
    if (s.parent && ids.has(s.parent)) children.set(s.parent, [...(children.get(s.parent) ?? []), s])
    else top.push(s)
  }
  const out: { space: Space; depth: number }[] = []
  const byName = (a: Space, b: Space) => a.name.localeCompare(b.name)
  const walk = (s: Space, depth: number) => {
    out.push({ space: s, depth })
    for (const c of (children.get(s.id) ?? []).sort(byName)) walk(c, depth + 1)
  }
  for (const s of top.sort(byName)) walk(s, 0)
  return out
}

const kindIcon = (kind: string) => (kind === "team" ? "users" : kind === "project" ? "folder" : "box")

/** The spaces store the place, its records and the space views share. */
function spacesStore(ctx: Ctx) {
  const has = () => ctx.api.has("rookery.spaces")
  const spaces = load(() => (has() ? ctx.api.spaces.list() : Promise.resolve([] as Space[])))
  const kindsList = load(() => (has() ? ctx.api.spaces.kinds() : Promise.resolve([] as SpaceKind[])))
  const reload = () => {
    void spaces.reload()
    void kindsList.reload()
  }
  // The place is made before the hub connects: read again whenever the connection changes.
  const stop = ctx.api.rpc.onChange(reload)
  return { has, spaces, kinds: kindsList, reload, stop }
}

type Store = ReturnType<typeof spacesStore>

function NewSpace(p: {
  ctx: Ctx
  store: Store
  open: { kind: string; parent?: string } | undefined
  onClose: () => void
  onMade: (s: Space) => void
}) {
  const kindOptions = () =>
    (p.store.kinds.value() ?? []).filter((k) => k.kind !== "personal").map((k) => ({ value: k.kind, label: k.label }))
  const parents = () => (p.store.spaces.value() ?? []).filter((s) => !s.personal && !s.archived && atLeast(s.level, "manage"))
  return (
    <Dialog
      open={!!p.open}
      onClose={p.onClose}
      title={p.open?.kind === "team" ? "New team" : "New project"}
      description="You own it, and can add members and change its settings."
    >
      <Show when={p.open} keyed>
        {(o) => (
          <Form
            fields={[
              { key: "name", kind: "text", title: "Name", required: true },
              { key: "kind", kind: "enum", title: "Kind", required: true, segmented: true, options: kindOptions() },
              {
                key: "key",
                kind: "text",
                title: "Key",
                help: "Starts references such as ROOK-12: 2 to 10 capital letters and digits. Made from the name if left empty, and never changes",
              },
              {
                key: "parent",
                kind: "enum",
                title: "In",
                help: "A space inside another gets its members and settings, unless it sets its own",
                options: [{ value: "", label: "Top level" }, ...parents().map((s) => ({ value: s.id, label: s.name }))],
              },
              { key: "description", kind: "longtext", title: "What it is for" },
            ]}
            value={{ kind: o.kind, parent: o.parent ?? "" }}
            submit="Make it"
            onSubmit={async (v) => {
              const s = await p.ctx.api.spaces.create({
                name: String(v.name).trim(),
                kind: String(v.kind),
                key: v.key ? String(v.key).trim().toUpperCase() : undefined,
                parent: v.parent ? String(v.parent) : undefined,
                description: v.description ? String(v.description) : undefined,
              })
              await p.store.spaces.reload()
              p.onMade(s)
            }}
          />
        )}
      </Show>
    </Dialog>
  )
}

/** The projects place, its records, and the views of a space. */
export function projectsPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  const store = spacesStore(ctx)
  const [making, setMaking] = createSignal<{ kind: string; parent?: string }>()
  const open = (s: Space) => ctx.ui.nav.open({ kind: k.space, id: s.id, label: s.name })
  const shown = () => (store.spaces.value() ?? []).filter((s) => !s.personal)
  const kindLabel = (kind: string) => store.kinds.value()?.find((x) => x.kind === kind)?.label ?? kind
  const menu = (s: Space) => [
    { label: "Open", run: () => open(s) },
    {
      label: "New project in it",
      disabled: !atLeast(s.level, "manage") || s.archived,
      run: () => setMaking({ kind: "project", parent: s.id }),
    },
  ]
  const records = () =>
    spaceTree(shown().filter((s) => !s.archived)).map(({ space: s, depth }) => ({
      id: s.id,
      label: `${"  ".repeat(depth)}${s.name}`,
      icon: kindIcon(s.kind),
      tone: "neutral" as Tone,
      meta: [kindLabel(s.kind), s.level].join(" · "),
      ref: { kind: k.space, id: s.id, label: s.name },
      menu: menu(s),
    }))
  const actions = () =>
    store.has()
      ? [
          { label: "New project", icon: "plus", run: () => setMaking({ kind: "project" }) },
          { label: "New team", icon: "plus", run: () => setMaking({ kind: "team" }) },
        ]
      : []
  function Layer() {
    return (
      <NewSpace
        ctx={ctx}
        store={store}
        open={making()}
        onClose={() => setMaking(undefined)}
        onMade={(s) => {
          setMaking(undefined)
          open(s)
        }}
      />
    )
  }
  function Projects() {
    if (!store.has()) return <Missing facet="rookery.spaces" what="Projects" />
    store.reload()
    const [archived, setArchived] = createSignal(false)
    const rows = () => spaceTree(shown().filter((s) => archived() || !s.archived))
    return (
      <Page label="Projects">
        <Section
          title="Teams and projects"
          sub="Each has its own members and settings, and passes both on to the spaces in it"
          end={
            <div style={{ display: "flex", gap: "8px", "align-items": "center" }}>
              <label class="sp-check sp-small">
                <input type="checkbox" checked={archived()} onChange={(e) => setArchived(e.currentTarget.checked)} /> Archived
              </label>
              <Button size="sm" onClick={() => setMaking({ kind: "team" })}>
                New team
              </Button>
              <Button size="sm" variant="primary" icon="plus" onClick={() => setMaking({ kind: "project" })}>
                New project
              </Button>
            </div>
          }
        >
          <Loading data={store.spaces} what="the projects">
            {() => (
              <Table
                rows={rows()}
                key={(r: { space: Space }) => r.space.id}
                onOpen={(r: { space: Space }) => open(r.space)}
                columns={[
                  {
                    key: "name",
                    title: "Name",
                    render: (r: { space: Space; depth: number }) => (
                      <span style={{ "padding-left": `${r.depth * 18}px` }}>
                        {r.space.name}
                        <Show when={r.space.archived}>
                          {" "}
                          <Badge>archived</Badge>
                        </Show>
                      </span>
                    ),
                  },
                  { key: "key", title: "Key", value: (r: { space: Space }) => r.space.key ?? "" },
                  { key: "kind", title: "Kind", value: (r: { space: Space }) => kindLabel(r.space.kind) },
                  { key: "level", title: "You can", value: (r: { space: Space }) => r.space.level },
                  { key: "created", title: "Made", value: (r: { space: Space }) => ago(r.space.createdAt) },
                ]}
                menu={(r: { space: Space }) => menu(r.space)}
                empty={
                  <Empty icon="folder" title="No projects yet">
                    Make a team for the people who work together, and projects in it. Everything a plugin keeps can live in a
                    project.
                  </Empty>
                }
              />
            )}
          </Loading>
        </Section>
      </Page>
    )
  }

  /** One space, from the store or by asking: a space the caller can view may not be in their list yet. */
  const spaceOf = (id: string) =>
    load(async () => store.spaces.value()?.find((s) => s.id === id) ?? (await ctx.api.spaces.get(id)))

  /** While a page of a space is open, it is the current space that calls to plugins carry. */
  const inSpace = (id: string) => onCleanup(ctx.api.enterSpace(id))

  function SpaceOverview(p: { target: Ref }) {
    inSpace(p.target.id)
    const space = spaceOf(p.target.id)
    const act = useAction(ctx)
    const people = usePeople(ctx)
    const [editing, setEditing] = createSignal(false)
    // The place's layer is not drawn on a space's own page, so the page has its own dialog for a space in it.
    const [makingHere, setMakingHere] = createSignal<{ kind: string; parent?: string }>()
    const reload = async () => {
      await store.spaces.reload()
      await space.reload()
    }
    const change = (what: string, r: Parameters<typeof ctx.api.spaces.update>[0]) =>
      act.run(what, async () => {
        await ctx.api.spaces.update(r)
        await reload()
      })
    const move = async (s: Space) => {
      const choices = (store.spaces.value() ?? []).filter(
        (x) => !x.personal && x.id !== s.id && !spaceChain(store.spaces.value() ?? [], x.id).some((c) => c.id === s.id),
      )
      const to = await ctx.ui.prompt<string>({
        title: `Move ${s.name}`,
        body: "It takes on the members and settings of the space it moves into.",
        field: {
          key: "parent",
          kind: "enum",
          title: "Into",
          options: [{ value: "", label: "Top level" }, ...choices.map((x) => ({ value: x.id, label: x.name }))],
        },
        value: s.parent ?? "",
        confirm: "Move",
      })
      if (to === undefined) return
      await change("Moving", to ? { id: s.id, parent: to } : { id: s.id, topLevel: true })
    }
    return (
      <Loading data={space} what="the space">
        {(s) => {
          const all = () => store.spaces.value() ?? []
          const path = () => spaceChain(all(), s.id).slice(0, -1)
          const inside = () => all().filter((x) => x.parent === s.id)
          const manage = () => atLeast(s.level, "manage")
          return (
            <Page label={s.name}>
              <Section
                title={s.name}
                end={
                  <Show when={manage()}>
                    <div style={{ display: "flex", gap: "6px" }}>
                      <Button size="sm" onClick={() => setEditing(true)}>
                        Edit
                      </Button>
                      <Show when={!s.personal}>
                        <Button size="sm" onClick={() => void move(s)}>
                          Move
                        </Button>
                        <Button
                          size="sm"
                          onClick={() => void change(s.archived ? "Restoring" : "Archiving", { id: s.id, archived: !s.archived })}
                        >
                          {s.archived ? "Restore" : "Archive"}
                        </Button>
                      </Show>
                    </div>
                  </Show>
                }
              >
                <Props
                  items={[
                    { label: "Kind", value: s.kind },
                    {
                      label: "In",
                      value: path().length
                        ? path()
                            .map((x) => x.name)
                            .join(" › ")
                        : "Top level",
                    },
                    { label: "Owner", value: people(s.owner) },
                    { label: "You can", value: s.level },
                    { label: "Slug", value: s.slug, mono: true },
                    ...(s.key ? [{ label: "Key", value: s.key, mono: true }] : []),
                    { label: "Made", value: ago(s.createdAt) },
                  ]}
                />
                <Show when={s.archived}>
                  <div class="sp-small sp-muted">Archived: kept as it is, out of the lists.</div>
                </Show>
              </Section>
              <About space={s} editable={manage() && !s.archived} />
              <Show when={!s.personal}>
                <Section
                  title="Inside"
                  sub="Spaces in this one get its members and settings"
                  end={
                    <Show when={manage() && !s.archived}>
                      <Button size="sm" icon="plus" onClick={() => setMakingHere({ kind: "project", parent: s.id })}>
                        New project in it
                      </Button>
                    </Show>
                  }
                >
                  <Show when={inside().length} fallback={<div class="sp-small sp-muted">Nothing inside yet.</div>}>
                    <div class="sp-list">
                      <For each={inside()}>
                        {(x) => (
                          <button type="button" class="sp-list__row sp-list__open" onClick={() => open(x)}>
                            <span class="sp-list__name">{x.name}</span>
                            <span class="sp-list__sub">{x.kind}</span>
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </Section>
              </Show>
              <NewSpace
                ctx={ctx}
                store={store}
                open={makingHere()}
                onClose={() => setMakingHere(undefined)}
                onMade={(made) => {
                  setMakingHere(undefined)
                  open(made)
                }}
              />
              <Dialog open={editing()} onClose={() => setEditing(false)} title={`Edit ${s.name}`}>
                <Form
                  fields={[{ key: "name", kind: "text", title: "Name", required: true }]}
                  value={{ name: s.name }}
                  submit="Save"
                  onSubmit={async (v) => {
                    await ctx.api.spaces.update({ id: s.id, name: String(v.name).trim() })
                    setEditing(false)
                    await reload()
                  }}
                />
              </Dialog>
            </Page>
          )
        }}
      </Loading>
    )
  }

  /** What a space is for, in the rich-text editor: Markdown, saved when the person says so. */
  function About(p: { space: Space; editable: boolean }) {
    const [draft, setDraft] = createSignal(p.space.description ?? "")
    const [base, setBase] = createSignal(p.space.description ?? "")
    const act = useAction(ctx)
    const changed = () => draft().trim() !== base().trim()
    const save = () =>
      act.run("Saving", async () => {
        const text = draft().trim()
        await ctx.api.spaces.update({ id: p.space.id, description: text })
        setBase(text)
        await store.spaces.reload()
      })
    return (
      <Section
        title="About"
        sub={p.editable ? "What it is for. Markdown works, / adds a block, and @ mentions someone" : undefined}
        end={
          <Show when={p.editable && changed()}>
            <div style={{ display: "flex", gap: "6px" }}>
              <Button size="sm" onClick={() => setDraft(base())}>
                Discard
              </Button>
              <Button size="sm" variant="primary" onClick={() => void save()}>
                Save
              </Button>
            </div>
          </Show>
        }
      >
        <Show when={p.editable || base()} fallback={<div class="sp-small sp-muted">No description yet.</div>}>
          <RichText
            ctx={ctx}
            label={`About ${p.space.name}`}
            value={draft()}
            onChange={setDraft}
            placeholder="What it is for"
            readOnly={!p.editable}
            features={{
              formatting: true,
              shortcuts: true,
              markdown: true,
              mentions: true,
              blocks: true,
              slash: true,
              drag: true,
            }}
            mentions={peopleSource(ctx)}
            images={imageByAddress(ctx)}
          />
        </Show>
      </Section>
    )
  }

  function SpaceMembers(p: { target: Ref }) {
    inSpace(p.target.id)
    return (
      <Page label="Members">
        <div class="sp-small sp-muted">
          Members are the grants on this space: view to read, use to take part, manage to change members and settings. Grants on
          the spaces it sits in count here too.
        </div>
        <GrantsEditor ctx={ctx} resource={spaceResource(p.target.id)} title="Members" />
      </Page>
    )
  }

  function SpaceSettings(p: { target: Ref }) {
    inSpace(p.target.id)
    return <SettingsPage ctx={ctx} space={p.target.id} initial="space" title={`Settings · ${p.target.label ?? ""}`} />
  }

  return {
    view: Projects,
    layer: Layer,
    actions,
    records,
    count: () => shown().filter((s) => !s.archived).length,
    reload: store.reload,
    stop: store.stop,
    views: { SpaceOverview, SpaceMembers, SpaceSettings },
  }
}
