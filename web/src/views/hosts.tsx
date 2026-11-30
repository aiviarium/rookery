// Hosts: the list, enrolling one with an invite, and a host's record (rename, labels, apply, remove).

import { Badge, Button, Callout, Dialog, Empty, Form, Props, State, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, Show } from "solid-js"
import type { HostEvent, HostInfo, HostInvited, HostType, Release } from "../api"
import { ago, atLeast, byProblems, hostTone, joinCommands, labelsText, parseLabels, validHostName, when } from "../format"
import type { Loaded } from "../load"
import { type Call, describe } from "../rpc"
import { CopyBlock, type Ctx, jobStarted, kinds, Loading, Missing, Page, Section, useAction } from "./common"

/** How long the watch waits before it starts again after it ended or failed. */
export const HOSTS_RETRY_MS = 3_000

/**
 * The hosts, shared by the place, its records in the sidebar and the host views: one Hosts.watch, the hosts as
 * they are and then each change. It starts on the first reload and starts again when it ends or fails.
 */
export function hostsStore(ctx: Ctx): Loaded<HostInfo[]> & { byId: (id: string) => HostInfo | undefined; stop: () => void } {
  const [value, setValue] = createSignal<HostInfo[] | undefined>(undefined)
  const [loading, setLoading] = createSignal(true)
  const [error, setError] = createSignal<string | undefined>(undefined)
  let call: Call | undefined
  let retry: ReturnType<typeof setTimeout> | undefined
  let stopped = false
  const watch = async () => {
    if (call || stopped) return
    if (!ctx.api.has("rookery.hosts")) {
      setValue([])
      setLoading(false)
      return
    }
    const c = ctx.api.hosts.watch()
    call = c
    const hosts = new Map<string, HostInfo>()
    let synced = false
    try {
      for await (const ev of c as AsyncIterable<HostEvent>) {
        if (ev.variant === "changed") hosts.set(ev.value.id, ev.value)
        else if (ev.variant === "removed") hosts.delete(ev.value)
        else synced = true
        if (synced) {
          setValue(() => byProblems([...hosts.values()]))
          setLoading(false)
          setError(undefined)
        }
      }
    } catch (e) {
      if (call === c) setError(describe(e))
    }
    if (call !== c) return
    call = undefined
    setLoading(false)
    if (!stopped) retry = setTimeout(() => void watch(), HOSTS_RETRY_MS)
  }
  const off = ctx.api.rpc.onChange(() => void watch())
  return {
    value,
    loading,
    error,
    reload: async () => {
      if (retry) clearTimeout(retry)
      retry = undefined
      await Promise.resolve()
      void watch()
    },
    set: (v) => setValue(() => v),
    byId: (id: string) => value()?.find((h) => h.id === id),
    stop: () => {
      stopped = true
      off()
      if (retry) clearTimeout(retry)
      call?.cancel()
      call = undefined
    },
  }
}

export function InviteResult(p: { ctx: Ctx; invited: HostInvited }) {
  const cmds = () => joinCommands(p.invited.invite)
  return (
    <div style={{ display: "flex", "flex-direction": "column", gap: "12px" }}>
      <Callout tone="ok" title={`${p.invited.host.name} is waiting to join`}>
        The invite works once, until {when(p.invited.invite.expiresAt)}. It is shown only now.
      </Callout>
      <div class="sp-small">On the machine, with the rookery binary installed:</div>
      <CopyBlock ctx={p.ctx} text={cmds().shell} label="join command" />
      <div class="sp-small">Or on a machine with nothing installed yet:</div>
      <CopyBlock ctx={p.ctx} text={cmds().curl} label="install command" />
    </div>
  )
}

/** The dialog that adds a host and shows its invite. */
export function AddHost(p: { ctx: Ctx; open: boolean; onClose: () => void; onAdded: () => void }) {
  const [invited, setInvited] = createSignal<HostInvited | undefined>()
  const close = () => {
    setInvited(undefined)
    p.onClose()
  }
  const fields = [
    { key: "name", kind: "text", title: "Name", required: true, help: "Letters, digits and -, unique among your hosts" },
    {
      key: "type",
      kind: "enum",
      title: "Type",
      required: true,
      options: [
        { value: "managed", label: "Managed: sessions, files, units and logs" },
        { value: "nest", label: "Nest: also applies a profile and hosts machines" },
        { value: "workstation", label: "Workstation: the whole profile" },
      ],
    },
    { key: "labels", kind: "text", title: "Labels", help: "key=value, separated by commas", mono: true },
  ]
  return (
    <Dialog open={p.open} onClose={close} title="Add a host" description="Rookery makes a one-time invite the host joins with.">
      <Show
        when={invited()}
        fallback={
          <Form
            fields={fields}
            value={{ type: "managed" }}
            submit="Make the invite"
            onSubmit={async (v) => {
              const name = String(v.name ?? "").trim()
              if (!validHostName(name)) throw new Error("A host's name is 1 to 63 letters, digits and -, not starting with -.")
              const labels = parseLabels(String(v.labels ?? ""))
              setInvited(await p.ctx.api.hosts.invite({ name, type: (v.type as HostType) ?? "managed", labels }))
              p.onAdded()
            }}
          />
        }
      >
        {(inv) => (
          <>
            <InviteResult ctx={p.ctx} invited={inv()} />
            <div class="sp-form__actions">
              <Button variant="primary" onClick={close}>
                Done
              </Button>
            </div>
          </>
        )}
      </Show>
    </Dialog>
  )
}

/** rookeryd's version on a host, and whether it is another build than the server's. */
export const rookerydText = (h: HostInfo) => (h.version ? `${h.version}${h.behind ? " (out of date)" : ""}` : "unknown")

/** Whether the caller can update a host's rookeryd now. */
export const updatable = (h: HostInfo) => h.state === "online" && atLeast(h.level, "manage")

/** Starts updating hosts' rookeryd; no ids: every online host the caller manages that is out of date. */
export function updateRookeryd(ctx: Ctx, act: ReturnType<typeof useAction>, hosts: HostInfo[], what: string) {
  return act.run("Updating rookeryd", async () =>
    jobStarted(ctx, what, await ctx.api.hosts.updateRookeryd(hosts.map((h) => h.id))),
  )
}

export function hostsPlace(ctx: Ctx, store: ReturnType<typeof hostsStore>) {
  const k = kinds(ctx.ns)
  return function Hosts() {
    if (!ctx.api.has("rookery.hosts")) return <Missing facet="rookery.hosts" what="Hosts" />
    void store.reload()
    const [adding, setAdding] = createSignal(false)
    const [release, setRelease] = createSignal<Release | undefined>()
    const act = useAction(ctx)
    const auto = useAction(ctx)
    if (ctx.api.has("rookery.release")) {
      ctx.api.release.current().then(setRelease, () => setRelease(undefined))
    }
    const behind = () => (store.value() ?? []).filter((h) => h.behind && updatable(h))
    const toggleAuto = (on: boolean) =>
      auto.run(
        "Changing updates",
        async () => setRelease(await ctx.api.release.setAutoUpdate(on)),
        on ? "Hosts update as they link" : "Hosts no longer update as they link",
      )
    const open = (h: HostInfo) => ctx.ui.nav.open({ kind: k.host, id: h.id, label: h.name })
    return (
      <Page label="Hosts">
        <Section
          title="Hosts"
          sub="Machines Rookery manages, each a node of the hub"
          end={
            <>
              <Show when={release()}>
                {(r) => (
                  <Button
                    size="sm"
                    busy={auto.busy()}
                    title={`The server offers rookery ${r().version}`}
                    onClick={() => void toggleAuto(!r().autoUpdate)}
                  >
                    {r().autoUpdate ? "Auto-update: on" : "Auto-update: off"}
                  </Button>
                )}
              </Show>
              <Show when={behind().length > 0}>
                <Button
                  size="sm"
                  busy={act.busy()}
                  onClick={() => void updateRookeryd(ctx, act, [], `Updating rookeryd on ${behind().length} hosts`)}
                >
                  Update all
                </Button>
              </Show>
              <Button variant="primary" icon="plus" onClick={() => setAdding(true)}>
                Add host
              </Button>
            </>
          }
        >
          <Loading data={store} what="the hosts">
            {(hosts) => (
              <Table
                rows={hosts}
                key={(h: HostInfo) => h.id}
                onOpen={open}
                columns={[
                  { key: "name", title: "Name", sortable: true },
                  { key: "state", title: "State", render: (h: HostInfo) => <State tone={hostTone(h.state)}>{h.state}</State> },
                  { key: "type", title: "Type", sortable: true },
                  { key: "labels", title: "Labels", value: (h: HostInfo) => labelsText(h.labels) },
                  {
                    key: "version",
                    title: "rookeryd",
                    render: (h: HostInfo) => (
                      <span>
                        {h.version ?? "unknown"}{" "}
                        <Show when={h.behind}>
                          <Badge tone="warn">out of date</Badge>
                        </Show>
                      </span>
                    ),
                  },
                  {
                    key: "lastSeenAt",
                    title: "Last seen",
                    value: (h: HostInfo) => (h.state === "online" ? "now" : ago(h.lastSeenAt)),
                  },
                ]}
                menu={(h: HostInfo) => [
                  { label: "Open", run: () => open(h) },
                  ...(updatable(h) && (h.behind || !h.build)
                    ? [
                        {
                          label: "Update rookeryd",
                          run: () => void updateRookeryd(ctx, act, [h], `Updating rookeryd on ${h.name}`),
                        },
                      ]
                    : []),
                ]}
                empty={
                  <Empty icon="nodes" title="No hosts yet">
                    Add a host: Rookery makes an invite, and the host joins with rookery host join.
                  </Empty>
                }
              />
            )}
          </Loading>
        </Section>
        <AddHost ctx={ctx} open={adding()} onClose={() => setAdding(false)} onAdded={() => void store.reload()} />
      </Page>
    )
  }
}

/** A host's record: what Rookery knows of it, and what can be done to the record. */
export function HostRecord(p: { ctx: Ctx; host: HostInfo; onChanged: () => void; onRemoved: () => void }) {
  const act = useAction(p.ctx)
  const manage = () => atLeast(p.host.level, "manage")
  const rename = async () => {
    const name = await p.ctx.ui.prompt<string>({
      title: `Rename ${p.host.name}`,
      field: { key: "name", kind: "text", title: "New name", required: true },
      value: p.host.name,
      confirm: "Rename",
    })
    if (!name || name === p.host.name) return
    await act.run("Renaming", () => p.ctx.api.hosts.update(p.host.id, { name }), "Renamed")
    p.onChanged()
  }
  const relabel = async () => {
    const text = await p.ctx.ui.prompt<string>({
      title: `Labels of ${p.host.name}`,
      body: "key=value, separated by commas. They replace the labels it has.",
      field: { key: "labels", kind: "text", title: "Labels", mono: true },
      value: labelsText(p.host.labels),
      confirm: "Save",
    })
    if (text === undefined) return
    await act.run("Saving the labels", () => p.ctx.api.hosts.update(p.host.id, { labels: parseLabels(text) }), "Saved")
    p.onChanged()
  }
  const remove = async () => {
    const ok = await p.ctx.ui.confirm({
      title: `Remove ${p.host.name}?`,
      body: "Rookery forgets the host, its grants, its certificate and its hub link. The machine itself stays.",
      confirm: "Remove",
      danger: true,
    })
    if (!ok) return
    await act.run("Removing", () => p.ctx.api.hosts.remove(p.host.id), `Removing ${p.host.name}`)
    p.onRemoved()
  }
  const apply = () => act.run("Applying", () => p.ctx.api.hosts.apply(p.host.id), `Applying ${p.host.name}`)
  const update = () => updateRookeryd(p.ctx, act, [p.host], `Updating rookeryd on ${p.host.name}`)
  return (
    <Section
      title={p.host.name}
      sub={<State tone={hostTone(p.host.state)}>{p.host.state}</State>}
      end={
        <Show when={manage()}>
          <Button size="sm" onClick={() => void rename()}>
            Rename
          </Button>
          <Button size="sm" onClick={() => void relabel()}>
            Labels
          </Button>
          <Show when={p.host.type !== "managed"}>
            <Button size="sm" busy={act.busy()} onClick={() => void apply()}>
              Apply
            </Button>
          </Show>
          <Show when={updatable(p.host) && (p.host.behind || !p.host.build)}>
            <Button size="sm" busy={act.busy()} onClick={() => void update()}>
              Update rookeryd
            </Button>
          </Show>
          <Button size="sm" variant="danger" onClick={() => void remove()}>
            Remove
          </Button>
        </Show>
      }
    >
      <Show when={p.host.problem}>
        {(pr) => (
          <Callout tone="warn" title={pr().message}>
            {pr().fix}
          </Callout>
        )}
      </Show>
      <Props
        items={[
          { label: "Id", value: p.host.id, mono: true },
          { label: "Type", value: p.host.type },
          { label: "Labels", value: labelsText(p.host.labels) || "none" },
          { label: "Overlay address", value: p.host.address ?? "not on the mesh yet", mono: !!p.host.address },
          { label: "rookeryd", value: rookerydText(p.host) },
          { label: "Last seen", value: p.host.state === "online" ? "now" : ago(p.host.lastSeenAt) },
          { label: "Added", value: when(p.host.createdAt) },
          { label: "Your level", value: <Badge>{p.host.level}</Badge> },
        ]}
      />
    </Section>
  )
}
