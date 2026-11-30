// Machines and the provisioners that make them: rookery.machines and rookery.provisioners. A provisioner is a
// facet a nest publishes; the arguments a machine takes are its createMachine method's input, read from its
// schema. A machine made with a host joins the mesh by itself, through the engine, and is applied; no SSH.

import {
  Badge,
  Button,
  bytesText,
  Callout,
  Control,
  createSteps,
  Empty,
  Field,
  Flow,
  Props,
  State,
  Table,
  validate,
} from "@aiviarium/sparrow-client/ui"
import { createEffect, createMemo, createSignal, For, Match, onCleanup, Show, Switch } from "solid-js"
import type {
  Catalogue,
  Created,
  HostInfo,
  HostType,
  Job,
  JobEvent,
  JobRef,
  LogItem,
  Machine,
  MachineState,
  PluginInfo,
  Problem,
  ProvisionerInfo,
  ProvisionerState,
  Tone,
} from "../api"
import { ago, atLeast, jobDone, validHostName } from "../format"
import { load } from "../load"
import { newHostName } from "../names"
import { describe } from "../rpc"
import { createForm, parseSize, startValues, structValue } from "../schema"
import { show } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, jobStarted as started, useAction } from "./common"
import { type FeatureDraft, FeaturePicker, featureDraft } from "./features"
import { Choice, followJob, JobProgress, waitOnline } from "./flows"
import { HOST_TYPE_LABEL, HOST_TYPE_TEXT, NESTING_PROVISIONERS } from "./hosttypes"
import { SchemaForm } from "./schemaform"

/** How often the machine list is read again while it is shown: their jobs move it on. */
export const MACHINES_EVERY_MS = 5_000

export const machineTone = (s: MachineState) =>
  s === "running" ? "ok" : s === "pending" ? "info" : s === "failed" ? "danger" : s === "stopped" ? "neutral" : "warn"

export const healthTone = (s: ProvisionerState | undefined) =>
  s === "ready" ? "ok" : s === "degraded" ? "warn" : s === undefined ? "neutral" : "danger"

const text = (b: Uint8Array) => new TextDecoder().decode(b)

type Step = "where" | "provisioner" | "arguments" | "name" | "features" | "review" | "progress"

const STEP_LABELS: Record<Step, string> = {
  where: "Where",
  provisioner: "Provisioner",
  arguments: "Settings",
  name: "Name",
  features: "Features",
  review: "Review",
  progress: "Making it",
}

/** What a machine's host can be. A nest only on a provisioner whose machines can host machines (NESTING_PROVISIONERS). */
function hostChoices(provisioner?: string): { value: HostType | "none"; title: string; text: string }[] {
  const t = (x: HostType) => ({ value: x, title: HOST_TYPE_LABEL[x], text: HOST_TYPE_TEXT[x] })
  return [
    t("workstation"),
    t("managed"),
    ...(provisioner && NESTING_PROVISIONERS.has(provisioner) ? [t("nest")] : []),
    { value: "none", title: "None", text: "Only the machine. It does not join as a host" },
  ]
}

/** The provisioners by the nest that offers them, in name order. */
function byNest(provs: readonly ProvisionerInfo[], hostName: (id: string) => string | undefined) {
  const groups = new Map<string, { key: string; title: string; items: ProvisionerInfo[] }>()
  for (const x of provs) {
    const key = x.node ?? ""
    const title = x.node ? (hostName(x.node) ?? `Host ${x.node.slice(0, 8)}`) : "The server"
    const g = groups.get(key) ?? { key, title, items: [] }
    g.items.push(x)
    groups.set(key, g)
  }
  return [...groups.values()]
    .sort((a, b) => a.title.localeCompare(b.title))
    .map((g) => ({ ...g, items: g.items.sort((a, b) => a.label.localeCompare(b.label)) }))
}

/**
 * Making a machine, as a flow of its own (sparrow.flow@1): the provisioner, its arguments, the name and the host it
 * becomes, that host's features, a review, then the job until the machine is online.
 */
function MakeMachine(p: {
  ctx: Ctx
  provisioners: ProvisionerInfo[]
  loading?: boolean
  loadError?: string
  open: boolean
  onClose: () => void
  onMade: () => void
}) {
  const k = kinds(p.ctx.ns)
  // The name is generated until someone types one.
  let named = false
  const hosts = load(async () => {
    const l = p.ctx.api.has("rookery.hosts") ? await p.ctx.api.hosts.list() : ([] as HostInfo[])
    if (!named) setName(newHostName(l.map((h) => h.name)))
    return l
  })
  const hasProfiles = p.ctx.api.has("rookery.profiles")
  const [chosen, setChosen] = createSignal<string>()
  // Where it runs: the host (nest) whose provisioners are offered. Asked only when more than one offers any.
  const [nest, setNest] = createSignal<string>()
  const [args, setArgs] = createSignal<Record<string, unknown>>({})
  const [argProblems, setArgProblems] = createSignal<Record<string, string>>({})
  const [name, setName] = createSignal("")
  const [nameError, setNameError] = createSignal<string>()
  const [hostType, setHostType] = createSignal<HostType | "none">("workstation")
  const [problems, setProblems] = createSignal<Problem[]>()
  const [made, setMade] = createSignal<{ name: string; made: Created }>()
  const job = followJob(p.ctx)
  const online = waitOnline(p.ctx)
  const [features, setFeatures] = createSignal<FeatureDraft>()
  const freshDraft = (c: Catalogue, t: HostType | "none" = hostType()) => {
    const d = featureDraft(c, [], () => setProblems(undefined))
    if (t !== "none") d.recommend(t)
    return d
  }
  const chooseType = (t: HostType | "none") => {
    setHostType(t)
    if (t !== "none") features()?.recommend(t)
  }
  const catalogue = load(async () => {
    if (!hasProfiles) return undefined
    const [c, plugins] = await Promise.all([
      p.ctx.api.profiles.catalogue(),
      p.ctx.api.has("rookery.plugins") ? p.ctx.api.plugins.list() : Promise.resolve([] as PluginInfo[]),
    ])
    setFeatures(freshDraft(c))
    return { catalogue: c, plugins }
  })
  const hostName = (id: string) => hosts.value()?.find((h) => h.id === id)?.name
  const prov = () => p.provisioners.find((x) => x.facet === chosen())
  const groups = createMemo(() => byNest(p.provisioners, hostName))
  const asksWhere = () => groups().length > 1
  const here = () => (asksWhere() ? groups().find((g) => g.key === nest()) : groups()[0])
  const form = createMemo(() => {
    const x = prov()
    return x ? createForm(p.ctx.api.provisioners.schema(x.facet)) : undefined
  })
  const takesFeatures = () => hasProfiles && (hostType() === "nest" || hostType() === "workstation")
  const steps = createMemo<Step[]>(() => [
    ...(asksWhere() ? (["where"] as const) : []),
    "provisioner",
    "arguments",
    "name",
    ...(takesFeatures() ? (["features"] as const) : []),
    "review",
    "progress",
  ])
  const s = createSteps<Step>({ steps, label: (x) => STEP_LABELS[x], final: ["progress"], describe })
  // The provisioners can arrive after the flow opened on how: once they ask where, start there.
  createEffect(
    () => asksWhere() && !nest() && s.step() === "provisioner",
    (back) => {
      if (back) s.go("where")
    },
  )

  const reset = () => {
    job.stop()
    online.stop()
    setHostType("workstation")
    const c = catalogue.value()
    setFeatures(c ? freshDraft(c.catalogue, "workstation") : undefined)
    setChosen(undefined)
    setNest(undefined)
    setArgs({})
    setArgProblems({})
    named = false
    setName(newHostName((hosts.value() ?? []).map((h) => h.name)))
    void hosts.reload()
    setNameError(undefined)
    setProblems(undefined)
    setMade(undefined)
    s.reset()
  }
  const close = () => {
    const m = made()
    const j = job.state()?.job
    if (m && !(j && jobDone(j.state))) started(p.ctx, `Making ${m.name}`, m.made.job)
    reset()
    p.onClose()
  }

  const pickWhere = (key: string) => {
    if (key !== nest()) {
      setNest(key)
      setChosen(undefined)
      setArgs({})
      setArgProblems({})
    }
    void s.next()
  }
  const pick = (x: ProvisionerInfo) => {
    if (x.facet !== chosen()) {
      setChosen(x.facet)
      setArgs({})
      setArgProblems({})
      if (hostType() === "nest" && !NESTING_PROVISIONERS.has(x.type)) chooseType("workstation")
    }
    void s.next()
  }
  const nextFromArguments = () =>
    s.next(() => {
      const f = form()
      if (!f) return false
      const bad = validate(f.fields, startValues(f, args()))
      setArgProblems(bad)
      return Object.keys(bad).length === 0
    })
  const nextFromName = () =>
    s.next(() => {
      const n = name().trim()
      if (!validHostName(n)) {
        setNameError("1 to 63 letters, digits and -, not starting with -.")
        return false
      }
      setName(n)
      setNameError(undefined)
    })
  const nextFromFeatures = () =>
    s.next(async () => {
      const d = features()
      if (!d || hostType() === "none") return
      const found = await p.ctx.api.profiles.check({ type: hostType() as HostType, features: d.uses(), settings: {} })
      setProblems(found)
      return found.length === 0
    })

  const create = () =>
    s.run(async () => {
      const x = prov()
      if (!x) return
      const ht = hostType()
      const m = await p.ctx.api.machines.create({
        name: name(),
        provisioner: x.facet,
        arguments: args(),
        host:
          ht === "none"
            ? undefined
            : {
                name: name(),
                type: ht,
                features: [],
                featureUses: takesFeatures() ? (features()?.uses() ?? []) : [],
                labels: {},
              },
      })
      p.onMade()
      setMade({ name: name(), made: m })
      s.go("progress")
      // Once the job is done, the host is asked until it is online.
      job.start(m.job.id, (j) => {
        if (j.state === "succeeded" && m.host) online.start(m.host)
      })
    })

  const done = () => {
    const j = job.state()?.job
    if (!j) return false
    if (j.state !== "succeeded") return jobDone(j.state)
    return !made()?.made.host || online.host()?.state === "online"
  }
  const heading = () => {
    switch (s.step()) {
      case "where":
        return "Where should it run?"
      case "provisioner":
        return asksWhere() ? `How should it run on ${here()?.title ?? "it"}?` : "How should it run?"
      case "arguments":
        return `Set up the ${prov()?.label ?? "machine"}`
      case "name":
        return "Name it"
      case "features":
        return `What should the ${hostType()} run?`
      case "review":
        return "Make it?"
      case "progress": {
        const x = made()
        const j = job.state()?.job
        if (!j || !jobDone(j.state)) return `Making ${x?.name ?? "the machine"}`
        if (j.state !== "succeeded") return `${x?.name} was not made`
        return done() ? `${x?.name} is ready` : `Waiting for ${x?.name} to come online`
      }
    }
  }
  const description = () => {
    switch (s.step()) {
      case "where":
      case "provisioner":
      case "name":
      case "review":
        return undefined
      case "arguments":
        return prov()?.description
      case "features":
        return "Applied when it joins."
      case "progress":
        return "It runs as a job. You can close this and follow it in Jobs."
    }
  }
  const footer = () => {
    switch (s.step()) {
      case "where":
      case "provisioner":
        return undefined
      case "arguments":
        return (
          <Button variant="primary" onClick={() => void nextFromArguments()}>
            Next
          </Button>
        )
      case "name":
        return (
          <Button variant="primary" onClick={() => void nextFromName()}>
            Next
          </Button>
        )
      case "features":
        return (
          <Button variant="primary" busy={s.busy()} onClick={() => void nextFromFeatures()}>
            Next
          </Button>
        )
      case "review":
        return (
          <Button variant="primary" busy={s.busy()} onClick={() => void create()}>
            Make it
          </Button>
        )
      case "progress": {
        const x = made()
        return (
          <>
            <Show when={x}>
              {(m) => (
                <Button
                  onClick={() => {
                    const id = m().made.job.id
                    close()
                    p.ctx.ui.nav.open({ kind: k.job, id, label: "machines.create" })
                  }}
                >
                  Open the job
                </Button>
              )}
            </Show>
            <Show when={done() && x?.made.host && online.host()?.state === "online"}>
              <Button
                variant="primary"
                onClick={() => {
                  const id = x!.made.host!
                  close()
                  p.ctx.ui.nav.open({ kind: k.host, id, label: x!.name })
                }}
              >
                Open its host
              </Button>
            </Show>
          </>
        )
      }
    }
  }
  const usable = (x: ProvisionerInfo) => atLeast(x.level, "use")

  return (
    <Flow
      open={p.open}
      onClose={close}
      title="Make a machine"
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      description={description()}
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      footer={footer()}
      size={s.is("features") ? "lg" : "md"}
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.step() === "where" || s.step() === "provisioner"}>
          <Show when={p.loadError}>{(e) => <Callout tone="danger">{`Could not read the provisioners: ${e()}`}</Callout>}</Show>
          <Show
            when={p.provisioners.length}
            fallback={
              <Show when={!p.loading} fallback={<Empty title="Looking for provisioners…" />}>
                <Show when={!p.loadError}>
                  <Empty title="No provisioners">Apply a nest with the docker/engine or incus/server feature.</Empty>
                </Show>
              </Show>
            }
          >
            <Show
              when={s.step() === "where"}
              fallback={
                <For each={here()?.items ?? []}>
                  {(x) => (
                    <button
                      type="button"
                      class="sp-flow__choice"
                      aria-pressed={x.facet === chosen() ? "true" : "false"}
                      disabled={!usable(x)}
                      onClick={() => pick(x)}
                    >
                      <span class="sp-flow__choice-title">
                        {x.label} <Badge>{x.type}</Badge>
                      </span>
                      <span class="sp-flow__choice-text">
                        {usable(x)
                          ? `${x.description ?? `Makes ${x.type} machines`}. ${x.machines === 1 ? "1 machine" : `${x.machines} machines`} so far.`
                          : "You may not use it."}
                      </span>
                    </button>
                  )}
                </For>
              }
            >
              <For each={groups()}>
                {(g) => (
                  <button
                    type="button"
                    class="sp-flow__choice"
                    aria-pressed={g.key === nest() ? "true" : "false"}
                    disabled={!g.items.some(usable)}
                    onClick={() => pickWhere(g.key)}
                  >
                    <span class="sp-flow__choice-title">{g.title}</span>
                    <span class="sp-flow__choice-text">
                      {g.items.some(usable) ? g.items.map((x) => x.label).join(", ") : "You may not use its provisioners."}
                    </span>
                  </button>
                )}
              </For>
            </Show>
          </Show>
        </Match>
        <Match when={s.step() === "arguments"}>
          <Show when={form()} keyed fallback={<Callout tone="warn">{prov()?.label} makes no machines.</Callout>}>
            {(f) => <SchemaForm schema={f} value={args()} problems={argProblems()} onChange={(v) => setArgs(v)} />}
          </Show>
        </Match>
        <Match when={s.step() === "name"}>
          <Field label="Name" required error={nameError()} for="make-machine-name">
            <Control
              id="make-machine-name"
              spec={{ key: "name", kind: "text", title: "Name", required: true }}
              value={name()}
              invalid={!!nameError()}
              onChange={(v) => {
                named = true
                setName(String(v ?? ""))
              }}
            />
          </Field>
          <Field label="Host">
            <div style={{ display: "flex", "flex-direction": "column", gap: "6px" }}>
              <For each={hostChoices(prov()?.type)}>
                {(c) => (
                  <Choice title={c.title} text={c.text} pressed={hostType() === c.value} onPick={() => chooseType(c.value)} />
                )}
              </For>
            </div>
          </Field>
        </Match>
        <Match when={s.step() === "features"}>
          <Loading data={catalogue} what="the features">
            {(c) => (
              <Show when={c && features()}>
                {(d) => (
                  <FeaturePicker
                    draft={d()}
                    catalogue={c!.catalogue}
                    plugins={c!.plugins}
                    type={hostType() as HostType}
                    problems={problems()}
                  />
                )}
              </Show>
            )}
          </Loading>
          <Show when={problems()?.filter((x) => x.path[0] !== "features" || x.path.length < 2)}>
            {(general) => (
              <Show when={general().length}>
                <Callout tone="danger">
                  <For each={general()}>{(x) => <div>{x.message}</div>}</For>
                </Callout>
              </Show>
            )}
          </Show>
        </Match>
        <Match when={s.step() === "review"}>
          <Props
            items={[
              { label: "Provisioner", value: `${prov()?.label ?? ""} (${prov()?.type ?? ""})` },
              { label: "On", value: (prov()?.node && hostName(prov()!.node!)) || "the server" },
              ...Object.entries(form() ? structValue(form()!, args()) : {}).map(([key, v]) => {
                const f = form()?.fields.find((x) => x.key === key)
                const size = f?.kind === "bytes" && typeof v === "string" ? parseSize(v) : undefined
                return { label: f?.title ?? key, value: size !== undefined ? bytesText(size) : show(v) }
              }),
              { label: "Name", value: name() },
              { label: "Host", value: hostType() === "none" ? "none: the machine only" : hostType() },
              ...(takesFeatures()
                ? [
                    {
                      label: "Features",
                      value:
                        (features()?.entries() ?? [])
                          .map(
                            (e) => catalogue.value()?.catalogue.features.find((f) => f.feature === e.feature)?.label ?? e.feature,
                          )
                          .join(", ") || "none",
                    },
                  ]
                : []),
            ]}
          />
        </Match>
        <Match when={s.step() === "progress"}>
          <JobProgress
            job={job.state()}
            extra={
              <Show when={made()?.made.host && job.state()?.job?.state === "succeeded"}>
                <State tone={online.host()?.state === "online" ? "ok" : "info"}>host {online.host()?.state ?? "joining"}</State>
              </Show>
            }
          />
        </Match>
      </Switch>
    </Flow>
  )
}

/**
 * The machines place: its view, its records with their actions, and the layer the making dialog lives in. The list
 * is read again every few seconds while the place is shown in either renderer.
 */
export function machinesPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  const has = () => ctx.api.has("rookery.machines")
  const machines = load(() => (has() ? ctx.api.machines.list() : Promise.resolve([] as Machine[])))
  const provs = load(() => (ctx.api.has("rookery.provisioners") ? ctx.api.provisioners.list() : Promise.resolve([])))
  let watchers = 0
  let timer: ReturnType<typeof setInterval> | undefined
  const watch = () => {
    if (watchers++ === 0) {
      void machines.reload()
      void provs.reload()
      timer = setInterval(() => void machines.reload(), MACHINES_EVERY_MS)
    }
    onCleanup(() => {
      if (--watchers === 0) clearInterval(timer)
    })
  }
  const act = useAction(ctx)
  const [making, setMaking] = createSignal(false)
  const [output, setOutput] = createSignal<{ name: string; text: string }>()
  const provName = (facet: string) => {
    const p = provs.value()?.find((x) => x.facet === facet)
    return p ? `${p.label} (${p.type})` : facet
  }
  const openHost = (r: Machine) => r.host && ctx.ui.nav.open({ kind: k.host, id: r.host, label: r.name })
  const power = (r: Machine, state: "running" | "stopped") =>
    void act.run(state === "running" ? "Starting" : "Stopping", async () => {
      started(ctx, `${state === "running" ? "Starting" : "Stopping"} ${r.name}`, await ctx.api.machines.setPower(r.id, state))
      await machines.reload()
    })
  const destroy = async (r: Machine) => {
    const ok = await ctx.ui.confirm({
      title: `Delete ${r.name}?`,
      body: r.host
        ? "The machine is destroyed, and its host forgotten. What it holds is lost."
        : "The machine is destroyed. What it holds is lost.",
      confirm: "Delete",
      danger: true,
    })
    if (ok)
      await act.run("Deleting", async () => {
        started(ctx, `Deleting ${r.name}`, await ctx.api.machines.destroy(r.id))
        await machines.reload()
      })
  }
  const exec = async (r: Machine) => {
    const command = await ctx.ui.prompt<string>({
      title: `Run a command in ${r.name}`,
      body: "As root, through the engine, with sh -c.",
      field: { key: "command", kind: "text", title: "Command", required: true, mono: true },
      confirm: "Run",
    })
    if (!command) return
    await act.run("Running", async () => {
      const res = await ctx.api.machines.exec(r.id, ["sh", "-c", command])
      const out = `exit ${String(res.exit)}\n${text(res.stdout)}${text(res.stderr)}`
      setOutput({ name: r.name, text: out })
      ctx.ui.toast({
        title: `${r.name}: exit ${String(res.exit)}`,
        description: out.slice(0, 600),
        tone: res.exit === 0 ? "ok" : "warn",
        duration: 15_000,
      })
    })
  }
  /** What can be done to a machine from its row, besides opening its host. */
  const menu = (r: Machine) => [
    { label: "Start", icon: "power", disabled: r.state === "running", run: () => power(r, "running") },
    { label: "Stop", icon: "x", disabled: r.state !== "running", run: () => power(r, "stopped") },
    { label: "Run a command", icon: "terminal", disabled: !atLeast(r.level, "manage"), run: () => void exec(r) },
    {
      label: "Refresh",
      icon: "refresh",
      run: () =>
        void act.run("Refreshing", async () => {
          await ctx.api.machines.refresh(r.id)
          await machines.reload()
        }),
    },
    { label: "Delete", icon: "trash", danger: true, disabled: !atLeast(r.level, "manage"), run: () => void destroy(r) },
  ]
  const records = () =>
    (machines.value() ?? []).map((r) => ({
      id: r.id,
      label: r.name,
      icon: "overview",
      tone: machineTone(r.state) as Tone,
      meta: [r.state, provName(r.provisioner), r.problem?.message].filter(Boolean).join(" · "),
      ref: r.host ? { kind: k.host, id: r.host, label: r.name } : { kind: k.machine, id: r.id, label: r.name },
      menu: menu(r),
    }))
  // The provisioners are read when the flow opens: the place is made before the hub has said what it offers.
  const make = () => {
    void provs.reload()
    setMaking(true)
  }
  const actions = () => (has() ? [{ label: "Make a machine", icon: "plus", run: make }] : [])
  function Layer() {
    watch()
    return (
      <MakeMachine
        ctx={ctx}
        provisioners={provs.value() ?? []}
        loading={provs.loading()}
        loadError={provs.error()}
        open={making()}
        onClose={() => setMaking(false)}
        onMade={() => void machines.reload()}
      />
    )
  }
  function Machines() {
    if (!has()) return <Missing facet="rookery.machines" what="Machines" />
    watch()
    return (
      <Page label="Machines">
        <Section
          title="Machines"
          end={
            <Button variant="primary" icon="plus" onClick={make}>
              Make a machine
            </Button>
          }
        >
          <Loading data={machines} what="the machines">
            {(list) => (
              <Table
                rows={list}
                key={(r: Machine) => r.id}
                onOpen={openHost}
                columns={[
                  { key: "name", title: "Name", sortable: true },
                  {
                    key: "state",
                    title: "State",
                    render: (r: Machine) => <State tone={machineTone(r.state)}>{r.state}</State>,
                  },
                  { key: "provisioner", title: "Provisioner", value: (r: Machine) => provName(r.provisioner) },
                  { key: "address", title: "Address", render: (r: Machine) => <span class="sp-mono">{r.address ?? ""}</span> },
                  { key: "host", title: "Host", value: (r: Machine) => (r.host ? "yes" : "no") },
                  {
                    key: "problem",
                    title: "",
                    render: (r: Machine) => (r.problem ? <Badge tone="danger">{r.problem.message}</Badge> : <span />),
                  },
                  { key: "createdAt", title: "Made", value: (r: Machine) => ago(r.createdAt) },
                ]}
                menu={(r: Machine) => [{ label: "Open its host", disabled: !r.host, run: () => openHost(r) }, ...menu(r)]}
                empty={
                  <Empty icon="nodes" title="No machines yet">
                    Make one with a provisioner: an Incus container or VM, or a Docker container on a nest.
                  </Empty>
                }
              />
            )}
          </Loading>
        </Section>
        <Show when={output()}>
          {(o) => (
            <Section title={`Output of ${o().name}`}>
              <pre class="sp-mono sp-card" style={{ margin: "0", padding: "8px", "white-space": "pre-wrap" }}>
                {o().text}
              </pre>
            </Section>
          )}
        </Show>
      </Page>
    )
  }
  return { view: Machines, layer: Layer, actions, records, count: () => machines.value()?.length }
}

export function provisionersPlace(ctx: Ctx) {
  return function Provisioners() {
    if (!ctx.api.has("rookery.provisioners")) return <Missing facet="rookery.provisioners" what="Provisioners" />
    const provs = load(() => ctx.api.provisioners.list())
    const act = useAction(ctx)
    const check = (x: ProvisionerInfo) =>
      void act.run("Checking", async () => {
        const h = await ctx.api.provisioners.check(x.facet)
        ctx.ui.toast({ title: `${x.label}: ${h.state}`, description: h.message, tone: healthTone(h.state) })
      })
    return (
      <Page label="Provisioners">
        <Section title="Provisioners">
          <Loading data={provs} what="the provisioners">
            {(list) => (
              <Table
                rows={list}
                key={(x: ProvisionerInfo) => x.facet}
                columns={[
                  { key: "label", title: "Provisioner", sortable: true },
                  { key: "type", title: "Type" },
                  { key: "machines", title: "Machines", value: (x: ProvisionerInfo) => String(x.machines) },
                  { key: "facet", title: "Facet", render: (x: ProvisionerInfo) => <span class="sp-mono">{x.facet}</span> },
                ]}
                menu={(x: ProvisionerInfo) => [{ label: "Check", run: () => check(x) }]}
                empty={<Empty title="No provisioners">Apply a nest with the docker/engine or incus/server feature.</Empty>}
              />
            )}
          </Loading>
        </Section>
      </Page>
    )
  }
}
