// A host's views (spec/ui.md 5.2): its overview, actions, sessions, files, units, logs and access. All but the
// overview talk to the host's own facet, host.<id>, through the hub: Rookery is not in the path.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import {
  Badge,
  Button,
  Callout,
  Dialog,
  Empty,
  Form,
  LogViewer,
  Props,
  Rows,
  Select,
  Stat,
  State,
  Table,
  TextField,
} from "@aiviarium/sparrow-client/ui"
import { createSignal, createUniqueId, For, Show } from "solid-js"
import type { FileInfo, HostInfo, JournalEntry, Level, LocalAccount, Session, SystemUnit, UnitVerb } from "../api"
import {
  actionBlocked,
  ago,
  atLeast,
  bytes,
  cleanPath,
  duration,
  joinPath,
  looksLikeText,
  priorityLevel,
  priorityName,
  rootOf,
  unitTone,
  when,
} from "../format"
import { load } from "../load"
import { GrantsEditor } from "./access"
import { type Ctx, kinds, Loading, Page, Section, useAction } from "./common"
import { FileEditor } from "./fileeditor"
import { HostRecord } from "./hosts"
import { FacetMethods } from "./methods"
import { SettingsPage } from "./settings"

type Target = { target: Ref }

/** The host a view draws, and whether its rookeryd is reachable through the hub. */
function useHost(ctx: Ctx, id: string) {
  const host = load(() => ctx.api.hosts.get(id))
  const reachable = () => ctx.api.host(id).reachable()
  return { host, reachable, h: ctx.api.host(id) }
}

function Offline(p: { host?: HostInfo }) {
  return (
    <Empty icon="nodes" title="The host is not connected">
      {p.host?.state === "pending"
        ? "It has not joined yet."
        : p.host?.lastSeenAt
          ? `Last seen ${ago(p.host.lastSeenAt)}.`
          : undefined}
    </Empty>
  )
}

/** Draws children only while the host's facet is there. */
function WhenReachable(p: { ctx: Ctx; id: string; children: () => any }) {
  const { host, reachable } = useHost(p.ctx, p.id)
  return (
    <Show when={reachable()} fallback={<Offline host={host.value()} />}>
      {p.children()}
    </Show>
  )
}

const filesAccountKey = (host: string) => `rookery.files.account.${host}`

/** The account the Files view acted as last on a host, or the agent. */
function savedFilesAccount(host: string): string {
  try {
    return localStorage.getItem(filesAccountKey(host)) || "agent"
  } catch {
    return "agent"
  }
}

function saveFilesAccount(host: string, account: string): void {
  try {
    if (account === "agent") localStorage.removeItem(filesAccountKey(host))
    else localStorage.setItem(filesAccountKey(host), account)
  } catch {
    // a per-viewer convenience only
  }
}

export function hostViews(ctx: Ctx, places: { hosts: string }) {
  const k = kinds(ctx.ns)
  const openSession = (host: string, s: Session, as: "push" | "side" = "push") =>
    ctx.ui.nav.open(
      { kind: k.session, id: s.id, label: s.title || s.command.join(" ") || s.kind, params: { host } },
      { place: places.hosts, as },
    )

  function HostOverview(p: Target) {
    const id = p.target.id
    const { host, reachable, h } = useHost(ctx, id)
    const page = load(() => (ctx.api.has("rookery.console") ? ctx.api.console.hostPage(id) : Promise.resolve(undefined)))
    const status = load(() => (reachable() ? h.status() : Promise.resolve(undefined)))
    const stats = load(() => (reachable() ? h.stats() : Promise.resolve(undefined)))
    return (
      <Page label="Host overview">
        <Loading data={host} what="the host">
          {(x) => (
            <HostRecord ctx={ctx} host={x} onChanged={() => void host.reload()} onRemoved={() => ctx.ui.nav.go(places.hosts)} />
          )}
        </Loading>
        <Show when={reachable()} fallback={<Offline host={host.value()} />}>
          <Show when={stats.value()}>
            {(s) => (
              <div class="sp-stats">
                <Stat
                  label="Load"
                  value={s()
                    .load.map((l) => l.toFixed(2))
                    .join(" ")}
                  hint={`${s().cpus} CPUs`}
                />
                <Stat label="CPU" value={`${Math.round(s().cpu * 100)}%`} />
                <Stat label="Memory" value={bytes(s().memory.used)} hint={`of ${bytes(s().memory.total)}`} />
                <Stat label="Units failed" value={String(s().units.failed)} tone={s().units.failed > 0 ? "danger" : "ok"} />
                <Stat label="Up" value={duration(s().uptimeMs)} />
              </div>
            )}
          </Show>
          <Show when={status.value()}>
            {(s) => (
              <Section title="System">
                <Props
                  items={[
                    { label: "Hostname", value: s().hostname, mono: true },
                    { label: "System", value: `${s().os.name} ${s().os.version} (${s().os.arch})` },
                    { label: "Kernel", value: s().os.kernel, mono: true },
                    { label: "rookeryd", value: s().version },
                    { label: "Booted", value: when(s().bootedAt) },
                    { label: "Sessions running", value: String(s().sessions) },
                    { label: "Features", value: s().features.join(", ") || "none" },
                    {
                      label: "File roots",
                      value:
                        s()
                          .roots.map((r) => r.path)
                          .join(", ") || "none",
                      mono: true,
                    },
                  ]}
                />
              </Section>
            )}
          </Show>
          <Show when={stats.value()?.filesystems.length}>
            <Section title="Disks">
              <Table
                rows={stats.value()!.filesystems}
                key={(f) => f.mount}
                columns={[
                  { key: "mount", title: "Mount" },
                  { key: "fstype", title: "Type" },
                  { key: "used", title: "Used", align: "end", value: (f) => bytes(f.used) },
                  { key: "total", title: "Size", align: "end", value: (f) => bytes(f.total) },
                ]}
              />
            </Section>
          </Show>
        </Show>
        <Show when={page.value()?.jobs.length}>
          <Section title="Jobs on this host">
            <Rows
              items={page.value()!.jobs.map((j) => ({
                id: j.id,
                label: j.kind,
                end: <Badge tone="info">running</Badge>,
                onOpen: () => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }),
              }))}
            />
          </Section>
        </Show>
      </Page>
    )
  }

  // The host's own operations, typed methods of rookery.host@1. A feature's actions come with its facet.
  type Builtin = {
    name: string
    label: string
    description?: string
    level: Level
    confirm?: string
    run: (h: ReturnType<typeof ctx.api.host>) => Promise<Session | undefined>
  }
  const builtins: Builtin[] = [
    {
      name: "update",
      label: "Update the system",
      description: "Upgrades the system's packages with apt, as root, in a session you can watch.",
      level: "manage",
      run: (h) => h.update(),
    },
    {
      name: "reboot",
      label: "Reboot",
      description: "Restarts the host.",
      level: "manage",
      confirm: "Reboot the host? Its sessions end.",
      run: async (h) => {
        await h.power("reboot", false)
        return undefined
      },
    },
  ]

  function RunAction(p: { host: string; action: Builtin; onClose: () => void }) {
    const run = async () => {
      const s = await p.action.run(ctx.api.host(p.host))
      p.onClose()
      if (s) openSession(p.host, s)
    }
    return (
      <Dialog open onClose={p.onClose} title={p.action.label} description={p.action.description}>
        <Show when={p.action.confirm}>{(q) => <Callout tone="warn">{q()}</Callout>}</Show>
        <Form fields={[]} value={{}} submit="Run" onSubmit={run} />
      </Dialog>
    )
  }

  function HostActions(p: Target) {
    const id = p.target.id
    const { host } = useHost(ctx, id)
    const [running, setRunning] = createSignal<Builtin>()
    const level = () => host.value()?.level
    return (
      <WhenReachable ctx={ctx} id={id}>
        {() => (
          <Page label="Host actions">
            <Section title="Actions">
              <Rows
                items={builtins.map((a) => {
                  const blocked = actionBlocked(a, level())
                  return {
                    id: a.name,
                    label: a.label,
                    sub: blocked ? `${a.description ?? ""} (${blocked})` : (a.description ?? ""),
                    end: (
                      <Button size="sm" disabled={!!blocked} onClick={() => setRunning(a)}>
                        Run
                      </Button>
                    ),
                  }
                })}
              />
            </Section>
            <For each={ctx.api.host(id).features()}>
              {(f) => (
                <Section title={f.feature} sub={f.facet}>
                  <FacetMethods ctx={ctx} facet={f.facet} level={level()} />
                </Section>
              )}
            </For>
            <Show when={running()}>{(a) => <RunAction host={id} action={a()} onClose={() => setRunning(undefined)} />}</Show>
          </Page>
        )}
      </WhenReachable>
    )
  }

  function HostSessions(p: Target) {
    const id = p.target.id
    const { host, h } = useHost(ctx, id)
    const manage = () => atLeast(host.value()?.level, "manage")
    const sessions = load(() => h.sessions(manage()))
    const act = useAction(ctx)
    const open = (root: boolean) =>
      act.run("Opening a terminal", async () => {
        const size = { cols: 120, rows: 32 }
        const s = root ? await h.openAs({ account: "root", size, title: "root" }) : await h.open({ kind: "terminal", size })
        openSession(id, s)
      })
    return (
      <WhenReachable ctx={ctx} id={id}>
        {() => (
          <Page label="Host sessions">
            <Section
              title="Sessions"
              sub="They keep running when you leave"
              end={
                <>
                  <Button size="sm" variant="primary" busy={act.busy()} onClick={() => void open(false)}>
                    New terminal
                  </Button>
                  <Show when={manage()}>
                    <Button size="sm" busy={act.busy()} onClick={() => void open(true)}>
                      Root terminal
                    </Button>
                  </Show>
                  <Button size="sm" icon="refresh" onClick={() => void sessions.reload()}>
                    Refresh
                  </Button>
                </>
              }
            >
              <Loading data={sessions} what="the sessions">
                {(list) => (
                  <Table
                    rows={list}
                    key={(s: Session) => s.id}
                    onOpen={(s: Session) => openSession(id, s)}
                    columns={[
                      { key: "title", title: "Session", value: (s: Session) => s.title || s.command.join(" ") || s.kind },
                      { key: "kind", title: "Kind" },
                      { key: "account", title: "As" },
                      {
                        key: "state",
                        title: "State",
                        render: (s: Session) => (
                          <State tone={s.state === "running" ? "ok" : "neutral"}>
                            {s.state === "exited" ? `exited ${s.exitCode ?? ""}` : s.state}
                          </State>
                        ),
                      },
                      { key: "startedAt", title: "Started", value: (s: Session) => ago(s.startedAt) },
                    ]}
                    menu={(s: Session) => [
                      { label: "Open", run: () => openSession(id, s) },
                      { label: "Open beside", run: () => openSession(id, s, "side") },
                      {
                        label: "Close",
                        danger: true,
                        run: () =>
                          void act.run("Closing", async () => {
                            await h.close(s.id)
                            await sessions.reload()
                          }),
                      },
                    ]}
                    empty={<Empty title="No sessions">Open a terminal to start one.</Empty>}
                  />
                )}
              </Loading>
            </Section>
          </Page>
        )}
      </WhenReachable>
    )
  }

  /** A folder of a host, as a segment under the host: the trail shows the folders drilled through. */
  const folderRef = (host: string, path: string): Ref => ({
    kind: k.folder,
    id: `${host}:${path}`,
    label: path === "/" ? "/" : path.slice(path.lastIndexOf("/") + 1),
    params: { host, path },
  })
  /** A file of a host, which the file panel shows. */
  const fileRef = (host: string, path: string, as?: string): Ref => ({
    kind: k.file,
    id: `${host}:${path}`,
    label: path.slice(path.lastIndexOf("/") + 1),
    params: { host, path, ...(as ? { as } : {}) },
  })

  /** The host's Files view: its roots, and the first one's folder; a folder opened from it drills in. */
  function HostFiles(p: Target) {
    return <FilesBrowser host={p.target.id} />
  }

  /** A folder drilled into from Files, or from the folder above it. */
  function FolderFiles(p: Target) {
    return (
      <Show when={p.target.params?.host} keyed>
        {(host) => <FilesBrowser host={host} dir={p.target.params?.path ?? "/"} />}
      </Show>
    )
  }

  function FilesBrowser(p: { host: string; dir?: string }) {
    const id = p.host
    const { h } = useHost(ctx, id)
    // The host's Files view browses here until a folder is opened; a folder segment shows its own path.
    const [local, setLocal] = createSignal<string>()
    const dir = () => p.dir ?? local()
    const [typed, setTyped] = createSignal(p.dir ?? "")
    const [pathError, setPathError] = createSignal<string>()
    // Who the methods act as: the agent, or for a manager root or another of the host's accounts, through the
    // methods ending in As, which an older rookeryd lacks. The choice is kept per host.
    const [account, setAccount] = createSignal(savedFilesAccount(id))
    const [accounts, setAccounts] = createSignal<LocalAccount[]>([])
    const find = (list: LocalAccount[], a: string) => (a === "agent" ? undefined : list.find((x) => x.name === a))
    // As the agent until the picked account is known to be there.
    const picked = () => find(accounts(), account())
    const as = () => picked()?.name
    // Only a manager reads the accounts, and only from a rookeryd that has the methods.
    const readAccounts = async () => {
      if (!h.filesAs()) return []
      try {
        const info = await ctx.api.hosts.get(id)
        return atLeast(info.level, "manage") ? await h.fileAccounts() : []
      } catch {
        return []
      }
    }
    // The host's view opens the first root by itself: the account's home, or the whole system for root, which
    // rookeryd lists first.
    const status = load(async () => {
      const [s, list] = await Promise.all([h.status(), readAccounts()])
      setAccounts(list)
      const first = (find(list, account())?.roots ?? s.roots)[0]
      if (!dir() && first) queueMicrotask(() => browse(first.path))
      return s
    })
    const act = useAction(ctx)
    const listing = load(async () => {
      const d = dir()
      return d ? h.list(d, as()) : null
    })
    /** Shows a folder here, without drilling: the host's own view picking a root. */
    const browse = (d: string) => {
      setLocal(d)
      setTyped(d)
      setPathError(undefined)
      void listing.reload()
    }
    /** Opens a folder: in from the one shown, or in place of it when it is not under it (a root, a typed path). */
    const go = (d: string) => {
      const here = dir()
      const under = !!here && d !== here && (here === "/" ? d.startsWith("/") : d.startsWith(`${here}/`))
      if (!p.dir && !under && d !== here) return browse(d)
      ctx.ui.nav.open(folderRef(id, d), { place: places.hosts, as: under ? "push" : "replace" })
    }
    const pick = (a: string) => {
      setAccount(a)
      saveFilesAccount(id, a)
      const first = (find(accounts(), a)?.roots ?? status.value()?.roots ?? [])[0]
      if (first) go(first.path)
      else void listing.reload()
    }
    const pathId = createUniqueId()
    // The field's own value: what was typed last may not be in the signal yet when Enter comes.
    const goTyped = () => {
      const d = cleanPath((document.getElementById(pathId) as HTMLInputElement | null)?.value ?? typed())
      if (!d) {
        setPathError("A path starts with /.")
        return
      }
      setPathError(undefined)
      go(d)
    }
    const roots = () => picked()?.roots ?? status.value()?.roots ?? []
    const actsAs = () => {
      const a = picked()
      if (!a) return "As the host's agent account: anywhere it may read, and written only where a root allows it"
      if (a.name === "root") return "As root: anywhere on the host, read and written"
      return `As ${a.user}: anywhere it may read, and written in its home and where the system lets it`
    }
    const writable = () => {
      const d = dir()
      return !!d && !!rootOf(roots(), d)?.writable
    }
    // A file opens in the file panel beside the folder, which stays where it is.
    const openFile = (f: FileInfo) => ctx.ui.nav.openPanel(`${ctx.ns}.file`, fileRef(id, f.path, as()))
    const upload = (file: File) =>
      act.run(
        "Uploading",
        async () => {
          await h.write_(joinPath(dir()!, file.name), new Uint8Array(await file.arrayBuffer()), true, as())
          await listing.reload()
        },
        `Uploaded ${file.name}`,
      )
    const remove = async (f: FileInfo) => {
      const ok = await ctx.ui.confirm({
        title: `Delete ${f.path}?`,
        body: f.kind === "directory" ? "The folder and everything in it go." : undefined,
        confirm: "Delete",
        danger: true,
      })
      if (ok)
        await act.run("Deleting", async () => {
          await h.remove(f.path, f.kind === "directory", as())
          await listing.reload()
        })
    }
    let picker: HTMLInputElement | undefined
    return (
      <WhenReachable ctx={ctx} id={id}>
        {() => (
          <Page label="Host files">
            <Loading data={status} what="the file roots">
              {() => (
                <Section
                  title={dir() ?? "Files"}
                  sub={actsAs()}
                  end={
                    <Show when={writable()}>
                      <Button size="sm" icon="plus" busy={act.busy()} onClick={() => picker?.click()}>
                        Upload
                      </Button>
                      <input
                        ref={(el: HTMLInputElement) => {
                          picker = el
                        }}
                        type="file"
                        hidden
                        aria-label="File to upload"
                        onChange={(ev: Event) => {
                          const f = (ev.currentTarget as HTMLInputElement).files?.[0]
                          if (f) void upload(f)
                        }}
                      />
                    </Show>
                  }
                >
                  <div class="rk-row rk-row--tight">
                    <Show when={accounts().length > 0}>
                      <span title="The account the file methods act as">
                        <Select
                          label="Act as"
                          value={as() ?? "agent"}
                          options={[
                            { value: "agent", label: "The agent" },
                            ...accounts()
                              .filter((a) => a.name !== "agent")
                              .map((a) => ({ value: a.name, label: a.name === a.user ? a.name : `${a.name} (${a.user})` })),
                          ]}
                          onChange={pick}
                        />
                      </span>
                    </Show>
                    <For each={roots()}>
                      {(r) => (
                        <Button
                          size="sm"
                          variant={dir() === r.path ? "primary" : "default"}
                          title={r.path}
                          onClick={() => go(r.path)}
                        >
                          {r.label ? `${r.label} (${r.path})` : r.path}
                        </Button>
                      )}
                    </For>
                  </div>
                  <form
                    class="rk-row"
                    onSubmit={(ev: SubmitEvent) => {
                      ev.preventDefault()
                      goTyped()
                    }}
                  >
                    <span class="rk-grow">
                      <TextField
                        id={pathId}
                        label="Path"
                        mono
                        invalid={!!pathError()}
                        placeholder="/path/to/a/folder"
                        value={typed()}
                        onChange={setTyped}
                      />
                    </span>
                    <Button type="submit" size="sm">
                      Go
                    </Button>
                  </form>
                  <Show when={pathError()}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
                  <Show when={dir()} fallback={<Empty title="Pick a root">Or type a path above.</Empty>}>
                    <Loading data={listing} what="the folder">
                      {(l) => (
                        <Table
                          rows={l?.entries ?? []}
                          key={(f: FileInfo) => f.path}
                          onOpen={(f: FileInfo) => (f.kind === "directory" ? go(f.path) : openFile(f))}
                          columns={[
                            {
                              key: "name",
                              title: "Name",
                              sortable: true,
                              value: (f: FileInfo) =>
                                `${f.path.slice(f.path.lastIndexOf("/") + 1)}${f.kind === "directory" ? "/" : ""}`,
                            },
                            {
                              key: "size",
                              title: "Size",
                              align: "end",
                              value: (f: FileInfo) => (f.kind === "file" ? bytes(f.size) : ""),
                            },
                            { key: "mode", title: "Mode", value: (f: FileInfo) => f.mode.toString(8) },
                            { key: "modifiedAt", title: "Changed", value: (f: FileInfo) => when(f.modifiedAt) },
                          ]}
                          menu={(f: FileInfo) => [
                            {
                              label: f.kind === "directory" ? "Open" : "Show",
                              icon: f.kind === "directory" ? "folder-open" : "file-text",
                              run: () => (f.kind === "directory" ? go(f.path) : openFile(f)),
                            },
                            { label: "Delete", icon: "trash", danger: true, disabled: !writable(), run: () => void remove(f) },
                          ]}
                          empty={<Empty title="Empty folder" />}
                        />
                      )}
                    </Loading>
                  </Show>
                </Section>
              )}
            </Loading>
          </Page>
        )}
      </WhenReachable>
    )
  }

  /** What a panel shows: the target it is given, else the one the panel has drilled to (spec/ui.md 5.13). */
  const panelTarget = (p: { target?: Ref }) => {
    const t = p.target ?? ctx.ui.nav.panelTarget()
    return t?.params?.host ? t : undefined
  }

  /** The file panel: a file of a host in the code editor, beside the folder it was opened from. */
  function FilePanel(p: { target?: Ref }) {
    return (
      <Show when={panelTarget(p)} keyed fallback={<Empty title="No file">Open one from a host's Files.</Empty>}>
        {(t) => {
          const { h } = useHost(ctx, t.params!.host!)
          const path = t.params!.path!
          const account = t.params?.as
          const file = load(async () => {
            const { info, data } = await h.read(path, undefined, account)
            return { info, text: looksLikeText(data) ? new TextDecoder().decode(data) : undefined }
          })
          // Where the file may be written: the roots of the account it is opened as.
          const roots = load(async () =>
            account ? ((await h.fileAccounts()).find((a) => a.name === account)?.roots ?? []) : (await h.status()).roots,
          )
          return (
            <Loading data={file} what="the file">
              {(f) => (
                <Section title={f.info.path} sub={`${bytes(f.info.size)}, changed ${when(f.info.modifiedAt)}`}>
                  <Show when={f.text !== undefined} fallback={<div class="sp-muted">A binary file.</div>}>
                    <Loading data={roots} what="where the file may be written">
                      {(rs) => (
                        <FileEditor
                          ctx={ctx}
                          path={f.info.path}
                          writable={!!rootOf(rs, f.info.path)?.writable}
                          store={{
                            read: () => h.read(path, undefined, account),
                            stat: () => h.stat(path, account),
                            write: (data, ifMatch) => h.write_(path, data, true, account, ifMatch),
                          }}
                        />
                      )}
                    </Loading>
                  </Show>
                </Section>
              )}
            </Loading>
          )
        }}
      </Show>
    )
  }

  /** A unit of a host, which the unit panel shows. */
  const unitRef = (host: string, name: string): Ref => ({
    kind: k.unit,
    id: `${host}:${name}`,
    label: name,
    params: { host, name },
  })

  function HostUnits(p: Target) {
    const id = p.target.id
    const { host, h } = useHost(ctx, id)
    const units = load(() => h.units())
    const act = useAction(ctx)
    const manage = () => atLeast(host.value()?.level, "manage")
    const verb = (u: SystemUnit, v: UnitVerb) =>
      act.run(
        `${v} ${u.name}`,
        async () => {
          await h.unitAct(u.name, v)
          await units.reload()
        },
        `${u.name}: ${v}`,
      )
    // A unit's detail and journal open in the unit panel beside the list.
    const show = (name: string) => ctx.ui.nav.openPanel(`${ctx.ns}.unit`, unitRef(id, name))
    return (
      <WhenReachable ctx={ctx} id={id}>
        {() => (
          <Page label="Host units">
            <Section
              title="Units"
              sub="systemd's units, failed first"
              end={
                <Button size="sm" icon="refresh" onClick={() => void units.reload()}>
                  Refresh
                </Button>
              }
            >
              <Loading data={units} what="the units">
                {(list) => (
                  <Table
                    rows={[...list].sort(
                      (a, b) => Number(b.active === "failed") - Number(a.active === "failed") || a.name.localeCompare(b.name),
                    )}
                    key={(u: SystemUnit) => u.name}
                    onOpen={(u: SystemUnit) => show(u.name)}
                    columns={[
                      { key: "name", title: "Unit", sortable: true },
                      {
                        key: "active",
                        title: "State",
                        render: (u: SystemUnit) => <State tone={unitTone(u)}>{`${u.active} (${u.sub})`}</State>,
                      },
                      { key: "enabled", title: "At boot", value: (u: SystemUnit) => u.enabled ?? "" },
                      { key: "description", title: "Description" },
                    ]}
                    menu={(u: SystemUnit) => [
                      { label: "Details", icon: "info", run: () => show(u.name) },
                      ...(["start", "stop", "restart", "reload", "enable", "disable"] as UnitVerb[]).map((v) => ({
                        label: v[0]!.toUpperCase() + v.slice(1),
                        disabled: !manage(),
                        danger: v === "stop" || v === "disable",
                        run: () => void verb(u, v),
                      })),
                    ]}
                    empty={<Empty title="No units" />}
                  />
                )}
              </Loading>
            </Section>
          </Page>
        )}
      </WhenReachable>
    )
  }

  /** The unit panel: a unit's state and its journal, beside the host's units. */
  function UnitPanel(p: { target?: Ref }) {
    return (
      <Show when={panelTarget(p)} keyed fallback={<Empty title="No unit">Open one from a host's Units.</Empty>}>
        {(t) => {
          const { h } = useHost(ctx, t.params!.host!)
          const name = t.params!.name!
          const detail = load(() => h.unit(name))
          const logs = load(async () => (await h.logs({ unit: name, limit: 100 })).entries)
          return (
            <Section title={name}>
              <Show when={detail.value()}>
                {(d) => (
                  <Props
                    items={["ActiveEnterTimestamp", "MainPID", "ExecMainStatus", "FragmentPath", "MemoryCurrent"]
                      .filter((key) => d().properties[key])
                      .map((key) => ({ label: key, value: d().properties[key]!, mono: true }))}
                  />
                )}
              </Show>
              <Journal entries={logs.value() ?? []} />
            </Section>
          )
        }}
      </Show>
    )
  }

  function Journal(p: { entries: readonly JournalEntry[] }) {
    return (
      <LogViewer
        title="Journal"
        entries={p.entries.map((e, id) => ({
          id,
          text: e.unit ? `${e.unit}: ${e.message}` : e.message,
          at: e.at,
          level: priorityLevel(e.priority),
        }))}
        timestamps
        follow={false}
        height="50vh"
        empty="No log lines."
      />
    )
  }

  function HostLogs(p: Target) {
    const id = p.target.id
    const { h } = useHost(ctx, id)
    const [filter, setFilter] = createSignal<{ unit?: string; priority?: number }>({})
    const logs = load(async () => (await h.logs({ ...filter(), limit: 300 })).entries)
    return (
      <WhenReachable ctx={ctx} id={id}>
        {() => (
          <Page label="Host logs">
            <Section title="Journal" sub="Needs manage on the host">
              <Form
                fields={[
                  { key: "unit", kind: "text", title: "Unit", placeholder: "all units", mono: true },
                  {
                    key: "priority",
                    kind: "enum",
                    title: "At least",
                    options: [0, 1, 2, 3, 4, 5, 6, 7].map((n) => ({ value: String(n), label: priorityName(n) })),
                  },
                ]}
                submit="Show"
                onSubmit={async (v) => {
                  setFilter({ unit: String(v.unit ?? "") || undefined, priority: v.priority ? Number(v.priority) : undefined })
                  await logs.reload()
                }}
              />
              <Loading data={logs} what="the journal">
                {(entries) => <Journal entries={entries} />}
              </Loading>
            </Section>
          </Page>
        )}
      </WhenReachable>
    )
  }

  function HostAccess(p: Target) {
    return (
      <Page label="Host access">
        <GrantsEditor ctx={ctx} resource={`host://${p.target.id.replace(/-/g, "")}`} title="Who may use this host" />
      </Page>
    )
  }

  /** The settings as they resolve on this machine, opened at its own level. */
  function HostSettings(p: Target) {
    return (
      <SettingsPage
        ctx={ctx}
        host={p.target.id.replace(/-/g, "")}
        hostName={p.target.label}
        initial="host"
        title={`Settings · ${p.target.label ?? "this machine"}`}
      />
    )
  }

  return {
    HostOverview,
    HostActions,
    HostSessions,
    HostFiles,
    FolderFiles,
    FilePanel,
    HostUnits,
    UnitPanel,
    HostLogs,
    HostAccess,
    HostSettings,
    openSession,
  }
}
