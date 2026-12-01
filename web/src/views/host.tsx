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
  Stat,
  State,
  Table,
} from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { HostInfo, JournalEntry, Level, Session, SystemUnit, UnitVerb } from "../api"
import { actionBlocked, ago, atLeast, bytes, duration, priorityLevel, priorityName, unitTone, when } from "../format"
import { load } from "../load"
import { GrantsEditor } from "./access"
import { type Ctx, kinds, Loading, Page, Section, useAction } from "./common"
import { filesViews } from "./files"
import { HostRecord } from "./hosts"
import { FacetMethods } from "./methods"
import { HerdrTerminals } from "./session"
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
      {p.host?.state !== "pending" && p.host?.lastSeenAt ? `Last seen ${ago(p.host.lastSeenAt)}` : undefined}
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

export function hostViews(ctx: Ctx, places: { hosts: string }) {
  const k = kinds(ctx.ns)
  const openSession = (host: string, s: Session, as: "push" | "side" = "push") =>
    ctx.ui.nav.open(
      { kind: k.session, id: s.id, label: s.title || s.command.join(" ") || s.kind, params: { host } },
      { place: places.hosts, as },
    )

  const files = filesViews(ctx, { useHost, WhenReachable, places })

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
    level: Level
    confirm?: string
    run: (h: ReturnType<typeof ctx.api.host>) => Promise<Session | undefined>
  }
  const builtins: Builtin[] = [
    {
      name: "update",
      label: "Update the system",
      level: "manage",
      run: (h) => h.update(),
    },
    {
      name: "reboot",
      label: "Reboot",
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
      <Dialog open onClose={p.onClose} title={p.action.label}>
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
                    empty={<Empty title="No sessions" />}
                  />
                )}
              </Loading>
            </Section>
            <HerdrTerminals ctx={ctx} host={id} />
          </Page>
        )}
      </WhenReachable>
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

  /** What a panel shows: the target it is given, else the one the panel has drilled to (spec/ui.md 5.13). */
  const panelTarget = (p: { target?: Ref }) => {
    const t = p.target ?? ctx.ui.nav.panelTarget()
    return t?.params?.host ? t : undefined
  }

  /** The unit panel: a unit's state and its journal, beside the host's units. */
  function UnitPanel(p: { target?: Ref }) {
    return (
      <Show when={panelTarget(p)} keyed fallback={<Empty title="No unit" />}>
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
            <Section title="Journal">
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
    ...files,
    HostUnits,
    UnitPanel,
    HostLogs,
    HostAccess,
    HostSettings,
    openSession,
  }
}
