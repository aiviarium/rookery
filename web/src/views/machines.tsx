// Machines and the provisioners that make them: rookery.machines and rookery.provisioners. A provisioner is a
// facet a nest publishes; the arguments a machine takes are its createMachine method's input, read from its
// schema. A machine made with a host joins the mesh by itself, through the engine, and is applied; no SSH.

import { Badge, Button, Callout, Control, Empty, Field, Flow, Props, State, Table, validate } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, onCleanup, Show, Switch } from "solid-js"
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
} from "../api"
import { ago, atLeast, jobDone, jobTone, validHostName } from "../format"
import { load } from "../load"
import { describe } from "../rpc"
import { createForm, structValue } from "../schema"
import { show } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
import { type FeatureDraft, FeaturePicker, featureDraft } from "./features"
import { SchemaForm } from "./schemaform"

/** How often the machine list is read again while it is shown: their jobs move it on. */
export const MACHINES_EVERY_MS = 5_000

export const machineTone = (s: MachineState) =>
  s === "running" ? "ok" : s === "pending" ? "info" : s === "failed" ? "danger" : s === "stopped" ? "neutral" : "warn"

export const healthTone = (s: ProvisionerState | undefined) =>
  s === "ready" ? "ok" : s === "degraded" ? "warn" : s === undefined ? "neutral" : "danger"

const text = (b: Uint8Array) => new TextDecoder().decode(b)

function started(ctx: Ctx, what: string, j: JobRef) {
  const k = kinds(ctx.ns)
  ctx.ui.toast({
    title: what,
    description: "It runs as a job.",
    tone: "info",
    action: { label: "Follow", run: () => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
  })
}

type Step = "provisioner" | "arguments" | "name" | "features" | "review" | "progress"

const STEP_LABELS: Record<Step, string> = {
  provisioner: "Provisioner",
  arguments: "Settings",
  name: "Name",
  features: "Features",
  review: "Review",
  progress: "Making it",
}

const HOST_TYPES: { value: HostType | "none"; label: string }[] = [
  { value: "managed", label: "Managed" },
  { value: "nest", label: "Nest" },
  { value: "workstation", label: "Workstation" },
  { value: "none", label: "None" },
]

/** Where a machine being made has got to. */
interface Progress {
  name: string
  made: Created
  job?: Job
  log: LogItem[]
  host?: HostInfo
}

/** The provisioners by the nest that offers them, in name order. */
function byNest(provs: readonly ProvisionerInfo[], hostName: (id: string) => string | undefined) {
  const groups = new Map<string, { title: string; items: ProvisionerInfo[] }>()
  for (const x of provs) {
    const key = x.node ?? ""
    const title = x.node ? (hostName(x.node) ?? `Host ${x.node.slice(0, 8)}`) : "The server"
    const g = groups.get(key) ?? { title, items: [] }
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
function MakeMachine(p: { ctx: Ctx; provisioners: ProvisionerInfo[]; open: boolean; onClose: () => void; onMade: () => void }) {
  const k = kinds(p.ctx.ns)
  const hosts = load(() => (p.ctx.api.has("rookery.hosts") ? p.ctx.api.hosts.list() : Promise.resolve([] as HostInfo[])))
  const hasProfiles = p.ctx.api.has("rookery.profiles")
  const [step, setStep] = createSignal<Step>("provisioner")
  const [chosen, setChosen] = createSignal<string>()
  const [args, setArgs] = createSignal<Record<string, unknown>>({})
  const [argProblems, setArgProblems] = createSignal<Record<string, string>>({})
  const [name, setName] = createSignal("")
  const [nameError, setNameError] = createSignal<string>()
  const [hostType, setHostType] = createSignal<HostType | "none">("managed")
  const [problems, setProblems] = createSignal<Problem[]>()
  const [error, setError] = createSignal<string>()
  const [busy, setBusy] = createSignal(false)
  const [progress, setProgress] = createSignal<Progress>()
  const [features, setFeatures] = createSignal<FeatureDraft>()
  const freshDraft = (c: Catalogue) => featureDraft(c, [], () => setProblems(undefined))
  const catalogue = load(async () => {
    if (!hasProfiles) return undefined
    const [c, plugins] = await Promise.all([
      p.ctx.api.profiles.catalogue(),
      p.ctx.api.has("rookery.plugins") ? p.ctx.api.plugins.list() : Promise.resolve([] as PluginInfo[]),
    ])
    setFeatures(freshDraft(c))
    return { catalogue: c, plugins }
  })
  let stopWatching = () => {}
  onCleanup(() => stopWatching())

  const hostName = (id: string) => hosts.value()?.find((h) => h.id === id)?.name
  const prov = () => p.provisioners.find((x) => x.facet === chosen())
  const form = createMemo(() => {
    const x = prov()
    return x ? createForm(p.ctx.api.provisioners.schema(x.facet)) : undefined
  })
  const takesFeatures = () => hasProfiles && (hostType() === "nest" || hostType() === "workstation")
  const steps = createMemo<Step[]>(() => [
    "provisioner",
    "arguments",
    "name",
    ...(takesFeatures() ? (["features"] as const) : []),
    "review",
    "progress",
  ])
  const go = (by: number) => {
    const l = steps()
    const i = l.indexOf(step())
    const next = l[Math.max(0, Math.min(l.length - 1, i + by))]!
    setError(undefined)
    setStep(next)
  }

  const reset = () => {
    stopWatching()
    stopWatching = () => {}
    const c = catalogue.value()
    setFeatures(c ? freshDraft(c.catalogue) : undefined)
    setStep("provisioner")
    setChosen(undefined)
    setArgs({})
    setArgProblems({})
    setName("")
    setNameError(undefined)
    setHostType("managed")
    setProblems(undefined)
    setError(undefined)
    setProgress(undefined)
  }
  const close = () => {
    const made = progress()
    if (made && !(made.job && jobDone(made.job.state))) started(p.ctx, `Making ${made.name}`, made.made.job)
    reset()
    p.onClose()
  }

  const pick = (x: ProvisionerInfo) => {
    if (x.facet !== chosen()) {
      setChosen(x.facet)
      setArgs({})
      setArgProblems({})
    }
    go(1)
  }
  const nextFromArguments = () => {
    const f = form()
    if (!f) return
    const bad = validate(f.fields, args())
    setArgProblems(bad)
    if (Object.keys(bad).length === 0) go(1)
  }
  const nextFromName = () => {
    const n = name().trim()
    if (!validHostName(n)) {
      setNameError("1 to 63 letters, digits and -, not starting with -.")
      return
    }
    setName(n)
    setNameError(undefined)
    go(1)
  }
  const nextFromFeatures = async () => {
    const d = features()
    if (!d || hostType() === "none") return go(1)
    setBusy(true)
    try {
      const found = await p.ctx.api.profiles.check({ type: hostType() as HostType, features: d.uses(), settings: {} })
      setProblems(found)
      if (found.length === 0) go(1)
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  const follow = (made: Created, n: string) => {
    setProgress({ name: n, made, log: [] })
    const call = p.ctx.api.jobs.watch(made.job.id)
    let stopped = false
    let timer: ReturnType<typeof setTimeout> | undefined
    stopWatching = () => {
      stopped = true
      call.cancel()
      if (timer) clearTimeout(timer)
    }
    const update = (f: (x: Progress) => Progress) => {
      const cur = progress()
      if (!stopped && cur) setProgress(f(cur))
    }
    // Once the job is done, the host is asked until it is online, for at most two minutes.
    const end = Date.now() + 120_000
    const poll = async () => {
      if (stopped || !made.host) return
      try {
        const h = await p.ctx.api.hosts.get(made.host)
        update((x) => ({ ...x, host: h }))
        if (h.state === "online") return
      } catch {
        // Asked again below.
      }
      if (Date.now() < end) timer = setTimeout(() => void poll(), 2000)
    }
    let last: Job | undefined
    void (async () => {
      try {
        for await (const ev of call as AsyncIterable<JobEvent>) {
          if (stopped) return
          if (ev.variant === "state") {
            last = ev.value
            update((x) => ({ ...x, job: ev.value }))
            if (ev.value.state === "succeeded") void poll()
          } else if (ev.variant === "log") update((x) => ({ ...x, log: [...x.log, ev.value].slice(-200) }))
        }
      } catch {
        // The watch ended or is not offered: the job is read below instead.
      }
      if (stopped || (last && jobDone(last.state))) return
      try {
        const j = await p.ctx.api.jobs.get(made.job.id)
        update((x) => ({ ...x, job: j }))
        if (j.state === "succeeded") void poll()
      } catch {
        // What was shown stays.
      }
    })()
  }
  const create = async () => {
    const x = prov()
    if (!x || busy()) return
    setBusy(true)
    setError(undefined)
    try {
      const ht = hostType()
      const made = await p.ctx.api.machines.create({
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
      setStep("progress")
      follow(made, name())
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }

  const done = () => {
    const x = progress()
    if (!x?.job) return false
    if (x.job.state !== "succeeded") return jobDone(x.job.state)
    return !x.made.host || x.host?.state === "online"
  }
  const heading = () => {
    switch (step()) {
      case "provisioner":
        return "Where should it run?"
      case "arguments":
        return `Set up the ${prov()?.label ?? "machine"}`
      case "name":
        return "Name it"
      case "features":
        return `What should the ${hostType()} run?`
      case "review":
        return "Make it?"
      case "progress": {
        const x = progress()
        if (!x?.job || !jobDone(x.job.state)) return `Making ${x?.name ?? "the machine"}`
        if (x.job.state !== "succeeded") return `${x.name} was not made`
        return done() ? `${x.name} is ready` : `Waiting for ${x.name} to come online`
      }
    }
  }
  const description = () => {
    switch (step()) {
      case "provisioner":
        return "Pick what makes the machine: the provisioners the nests offer, by nest."
      case "arguments":
        return prov()?.description ?? "What the provisioner needs to know."
      case "name":
        return "A machine with a host joins the mesh by itself, and is applied."
      case "features":
        return "Plugin features for its profile, applied when it joins. You can change them later in its profile."
      case "review":
        return "Check what will be made."
      case "progress":
        return "It runs as a job; you can close this and follow it from Jobs."
    }
  }
  const back = () => {
    const s = step()
    return s === "provisioner" || s === "progress" ? undefined : () => go(-1)
  }
  const footer = () => {
    switch (step()) {
      case "provisioner":
        return undefined
      case "arguments":
        return (
          <Button variant="primary" onClick={nextFromArguments}>
            Next
          </Button>
        )
      case "name":
        return (
          <Button variant="primary" onClick={nextFromName}>
            Next
          </Button>
        )
      case "features":
        return (
          <Button variant="primary" busy={busy()} onClick={() => void nextFromFeatures()}>
            Next
          </Button>
        )
      case "review":
        return (
          <Button variant="primary" busy={busy()} onClick={() => void create()}>
            Make it
          </Button>
        )
      case "progress": {
        const x = progress()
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
            <Show when={done() && x?.made.host && x.host?.state === "online"}>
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
      steps={steps().map((id) => ({ id, label: STEP_LABELS[id] }))}
      step={step()}
      heading={heading()}
      description={description()}
      onBack={back()}
      closeLabel={step() === "progress" ? "Close" : "Cancel"}
      footer={footer()}
      size={step() === "features" ? "lg" : "md"}
    >
      <Show when={error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={step() === "provisioner"}>
          <Show
            when={p.provisioners.length}
            fallback={<Empty title="No provisioners">Apply a nest with the docker/engine or incus/server feature.</Empty>}
          >
            <For each={byNest(p.provisioners, hostName)}>
              {(g) => (
                <section style={{ display: "flex", "flex-direction": "column", gap: "8px" }} aria-label={g.title}>
                  <div class="sp-section__title">{g.title}</div>
                  <For each={g.items}>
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
                </section>
              )}
            </For>
          </Show>
        </Match>
        <Match when={step() === "arguments"}>
          <Show when={form()} keyed fallback={<Callout tone="warn">{prov()?.label} makes no machines.</Callout>}>
            {(f) => <SchemaForm schema={f} value={args()} problems={argProblems()} onChange={(v) => setArgs(v)} />}
          </Show>
        </Match>
        <Match when={step() === "name"}>
          <Field label="Name" required error={nameError()} help="The machine's, and its host's" for="make-machine-name">
            <Control
              id="make-machine-name"
              spec={{ key: "name", kind: "text", title: "Name", required: true }}
              value={name()}
              invalid={!!nameError()}
              onChange={(v) => setName(String(v ?? ""))}
            />
          </Field>
          <Field
            label="Host"
            for="make-machine-host"
            help="What it becomes: a nest or a workstation is applied with its features; none makes the machine only"
          >
            <Control
              id="make-machine-host"
              spec={{ key: "hostType", kind: "enum", title: "Host", required: true, segmented: true, options: HOST_TYPES }}
              value={hostType()}
              onChange={(v) => setHostType(v as HostType | "none")}
            />
          </Field>
        </Match>
        <Match when={step() === "features"}>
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
        <Match when={step() === "review"}>
          <Props
            items={[
              { label: "Provisioner", value: `${prov()?.label ?? ""} (${prov()?.type ?? ""})` },
              { label: "On", value: (prov()?.node && hostName(prov()!.node!)) || "the server" },
              ...Object.entries(form() ? structValue(form()!, args()) : {}).map(([key, v]) => ({
                label: form()?.fields.find((f) => f.key === key)?.title ?? key,
                value: show(v),
              })),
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
        <Match when={step() === "progress"}>
          <Show when={progress()}>
            {(x) => (
              <>
                <div style={{ display: "flex", gap: "8px", "align-items": "center" }}>
                  <State tone={x().job ? jobTone(x().job!.state) : "info"}>{x().job?.state ?? "queued"}</State>
                  <Show when={x().made.host && x().job?.state === "succeeded"}>
                    <State tone={x().host?.state === "online" ? "ok" : "info"}>host {x().host?.state ?? "joining"}</State>
                  </Show>
                </div>
                <Show when={x().job?.failure}>
                  {(f) => (
                    <Callout tone="danger" title="It failed">
                      {f().message}
                    </Callout>
                  )}
                </Show>
                <pre
                  class="sp-mono sp-card"
                  style={{ margin: "0", padding: "8px", "max-height": "320px", overflow: "auto", "white-space": "pre-wrap" }}
                >
                  {x()
                    .log.map((l) => l.text)
                    .join("\n") || "Waiting for the job…"}
                </pre>
              </>
            )}
          </Show>
        </Match>
      </Switch>
    </Flow>
  )
}

export function machinesPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Machines() {
    if (!ctx.api.has("rookery.machines")) return <Missing facet="rookery.machines" what="Machines" />
    const machines = load(() => ctx.api.machines.list())
    const provs = load(() => (ctx.api.has("rookery.provisioners") ? ctx.api.provisioners.list() : Promise.resolve([])))
    const timer = setInterval(() => void machines.reload(), MACHINES_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    const act = useAction(ctx)
    const [making, setMaking] = createSignal(false)
    const [output, setOutput] = createSignal<{ name: string; text: string }>()
    const provName = (facet: string) => {
      const p = provs.value()?.find((x) => x.facet === facet)
      return p ? `${p.label} (${p.type})` : facet
    }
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
        setOutput({ name: r.name, text: `exit ${String(res.exit)}\n${text(res.stdout)}${text(res.stderr)}` })
      })
    }
    return (
      <Page label="Machines">
        <Section
          title="Machines"
          sub="Containers and VMs the provisioners made; a host's machine joins the mesh and is applied"
          end={
            <Button variant="primary" icon="plus" onClick={() => setMaking(true)}>
              Make a machine
            </Button>
          }
        >
          <Loading data={machines} what="the machines">
            {(list) => (
              <Table
                rows={list}
                key={(r: Machine) => r.id}
                onOpen={(r: Machine) => r.host && ctx.ui.nav.open({ kind: k.host, id: r.host, label: r.name })}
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
                menu={(r: Machine) => [
                  {
                    label: "Open its host",
                    disabled: !r.host,
                    run: () => r.host && ctx.ui.nav.open({ kind: k.host, id: r.host, label: r.name }),
                  },
                  { label: "Start", disabled: r.state === "running", run: () => power(r, "running") },
                  { label: "Stop", disabled: r.state !== "running", run: () => power(r, "stopped") },
                  { label: "Run a command", disabled: !atLeast(r.level, "manage"), run: () => void exec(r) },
                  {
                    label: "Refresh",
                    run: () =>
                      void act.run("Refreshing", async () => {
                        await ctx.api.machines.refresh(r.id)
                        await machines.reload()
                      }),
                  },
                  { label: "Delete", danger: true, disabled: !atLeast(r.level, "manage"), run: () => void destroy(r) },
                ]}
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
        <MakeMachine
          ctx={ctx}
          provisioners={provs.value() ?? []}
          open={making()}
          onClose={() => setMaking(false)}
          onMade={() => void machines.reload()}
        />
      </Page>
    )
  }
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
        <Section title="Provisioners" sub="Where machines are made: a nest offers them once it is applied with Incus or Docker">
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
