// Docker services (rookery.services@1): the list, making one as a flow, and a service's views: its overview,
// its settings (the spec, saved as revisions), revisions, logs and a shell in its container. A service is keyed by
// its id; its name is for display.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import {
  Badge,
  Button,
  Callout,
  Control,
  copyText,
  createSteps,
  Dialog,
  Empty,
  Flow,
  IconButton,
  LogViewer,
  Menu,
  Props,
  Rows,
  State,
  Table,
} from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, onCleanup, Show, Switch } from "solid-js"
import type {
  Container,
  HostInfo,
  JobRef,
  LogItem,
  Revision,
  Service,
  ServiceSpec,
  ServiceState,
  ServiceStatus,
  Tone,
  Volume,
} from "../api"
import { ago, atLeast, jobDone, when } from "../format"
import { load } from "../load"
import { Code, describe, RpcError } from "../rpc"
import { fromValue } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, jobStarted as started, useAction, usePeople } from "./common"
import { Choice, followJob, JobProgress } from "./flows"
import {
  ComposeEditor,
  type Draft,
  type DraftEdit,
  draftProblems,
  EnvEditor,
  emptyDraft,
  envProblems,
  envText,
  FilesEditor,
  fromSpec,
  generatedName,
  ImageEditor,
  imageProblems,
  mountProblems,
  mountText,
  nameProblem,
  newVolumes,
  PortsEditor,
  type Problems,
  portProblems,
  portText,
  RuntimeEditor,
  setEnvSecret,
  specChanges,
  TextField,
  toSpec,
  VolumesEditor,
} from "./servicespec"
import { Terminal } from "./session"

/** How often a list or a service's overview is read again while shown: jobs move them on. */
export const SERVICES_EVERY_MS = 5_000
/** The namespace of the secrets a service's environment names. */
export const SECRETS_NS = "rookery.services"

export const serviceTone = (s: ServiceState): Tone =>
  s === "running"
    ? "ok"
    : s === "deploying"
      ? "info"
      : s === "failed"
        ? "danger"
        : s === "degraded" || s === "unknown"
          ? "warn"
          : "neutral"

export const containerTone = (c: Container): Tone =>
  c.health === "unhealthy" || c.state === "dead"
    ? "danger"
    : c.state === "restarting" || c.health === "starting"
      ? "warn"
      : c.state === "running"
        ? "ok"
        : c.state === "exited" && c.exitCode
          ? "danger"
          : "neutral"

export const containerText = (c: Container) =>
  `${c.state}${c.health !== "none" ? `, ${c.health}` : ""}${c.state === "exited" && c.exitCode !== undefined ? ` (${c.exitCode})` : ""}`

/** Whether a host has docker/engine applied: its feature's facet is there. */
export const hasDocker = (ctx: Ctx, host: string) =>
  ctx.api
    .host(host)
    .features()
    .some((f) => f.feature === "docker/engine")

/** The hosts a service can go on. */
export async function dockerHosts(ctx: Ctx): Promise<HostInfo[]> {
  if (!ctx.api.has("rookery.hosts")) return []
  return (await ctx.api.hosts.list()).filter((h) => hasDocker(ctx, h.id)).sort((a, b) => a.name.localeCompare(b.name))
}

/** The names of the secrets an environment can name, or undefined without rookery.secrets. */
function loadSecrets(ctx: Ctx) {
  return load(async () =>
    ctx.api.has("rookery.secrets")
      ? (await ctx.api.secrets.list(SECRETS_NS)).map((s) => s.key.name).sort()
      : (undefined as string[] | undefined),
  )
}

/** The name a new secret gets: the service's and the variable's, in lower case. */
export function secretName(service: string, variable: string): string {
  return `${service}-${variable}`
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
}

/** Asks for a variable's secret value in one dialog and sets it under a name made from the service's and the variable's; gives the name. */
async function newSecret(ctx: Ctx, service: string, variable: string): Promise<string | undefined> {
  const name = secretName(service || "service", variable || "secret")
  const value = await ctx.ui.prompt<string>({
    title: `Secret for ${variable || "the variable"}`,
    body: `Kept as ${name}.`,
    field: { key: "value", kind: "secret", title: "Value", required: true },
    confirm: "Set",
  })
  if (value === undefined || value === null) return undefined
  try {
    await ctx.api.secrets.set(SECRETS_NS, name, String(value))
  } catch (e) {
    ctx.ui.toast({ title: "Setting the secret failed", description: describe(e), tone: "danger", duration: 10_000 })
    return undefined
  }
  return name
}

/** Makes the draft's new volumes on a host; one that is there already is fine. */
async function makeVolumes(ctx: Ctx, host: string, d: Draft) {
  for (const v of newVolumes(d)) {
    try {
      await ctx.api.volumes.create(host, v.name, v.owner)
    } catch (e) {
      if (!(e instanceof RpcError && e.code === Code.alreadyExists)) throw e
    }
  }
}

/** A draft as a signal, edited by the spec's editors. */
function draftEdit(initial: Draft, onChange?: () => void) {
  const [draft, setDraft] = createSignal(initial)
  const [problems, setProblems] = createSignal<Problems>({})
  const [checking, setChecking] = createSignal(false)
  const edit: DraftEdit & { set: (d: Draft) => void; check: (f: (d: Draft) => Problems) => boolean; showAll: () => void } = {
    draft,
    problems: () => (checking() ? draftProblems(draft()) : problems()),
    update: (f) => {
      setDraft((d) => f(d))
      setProblems({})
      onChange?.()
    },
    set: (d) => {
      setDraft(() => d)
      setProblems({})
      setChecking(false)
    },
    check: (f) => {
      const found = f(draft())
      setProblems(found)
      return Object.keys(found).length === 0
    },
    showAll: () => setChecking(true),
  }
  return edit
}

// ---------------------------------------------------------------------------------------------------------------
// Making a service
// ---------------------------------------------------------------------------------------------------------------

type Step = "basics" | "image" | "ports" | "volumes" | "env" | "review" | "progress"
const STEP_LABELS: Record<Step, string> = {
  basics: "Basics",
  image: "Image",
  ports: "Ports",
  volumes: "Volumes",
  env: "Environment",
  review: "Review",
  progress: "Deploy",
}
const STEPS: Step[] = ["basics", "image", "ports", "volumes", "env", "review", "progress"]

/** Making a service as a flow (sparrow.flow@1): basics, image, ports, volumes, environment, review, then its deploy. */
export function NewServiceFlow(p: { ctx: Ctx; open: boolean; host?: string; onClose: () => void; onMade?: () => void }) {
  const k = kinds(p.ctx.ns)
  const hosts = load(() => dockerHosts(p.ctx))
  const secrets = loadSecrets(p.ctx)
  const [name, setName] = createSignal(generatedName())
  const [nameError, setNameError] = createSignal<string>()
  const [picked, setHost] = createSignal<string | undefined>(p.host)
  // The first host stands until another is picked, so Next works at once.
  const host = () => picked() ?? hosts.value()?.[0]?.id
  const edit = draftEdit(emptyDraft())
  const volumes = load(async () => {
    const h = host()
    return h ? await p.ctx.api.volumes.list(h).catch(() => [] as Volume[]) : ([] as Volume[])
  })
  const [made, setMade] = createSignal<Service>()
  const [deployJob, setDeployJob] = createSignal<JobRef>()
  const job = followJob(p.ctx)
  const s = createSteps<Step>({ steps: () => STEPS, label: (x) => STEP_LABELS[x], final: ["progress"], describe })
  const hostName = (id?: string) => hosts.value()?.find((h) => h.id === id)?.name ?? ""

  const reset = () => {
    job.stop()
    setName(generatedName())
    setNameError(undefined)
    setHost(p.host)
    edit.set(emptyDraft())
    setMade(undefined)
    setDeployJob(undefined)
    s.reset()
  }
  const close = () => {
    const j = deployJob()
    const st = job.state()?.job
    if (j && !(st && jobDone(st.state))) started(p.ctx, `Deploying ${made()?.name ?? "the service"}`, j)
    reset()
    p.onClose()
  }
  const openService = (svc: Service) => {
    close()
    p.ctx.ui.nav.open({ kind: k.service, id: svc.id, label: svc.name })
  }

  const nextFromBasics = () =>
    s.next(() => {
      const n = name().trim()
      const bad = nameProblem(n)
      setNameError(bad)
      if (bad) return false
      setName(n)
      if (!host()) throw new Error("Pick a host.")
      void volumes.reload()
    })
  const nextChecked = (f: (d: Draft) => Problems) => s.next(() => edit.check(f))

  const create = (deploy: boolean) =>
    s.run(async () => {
      const h = host()
      if (!h) return
      let svc = made()
      if (!svc) {
        await makeVolumes(p.ctx, h, edit.draft())
        svc = await p.ctx.api.services.create(name(), h, toSpec(edit.draft()))
        setMade(svc)
        p.onMade?.()
      }
      if (!deploy) {
        p.ctx.ui.toast({ title: `Made ${svc.name}`, tone: "ok" })
        openService(svc)
        return
      }
      const j = await p.ctx.api.services.deploy(svc.id)
      setDeployJob(j)
      s.go("progress")
      job.start(j.id)
    })

  const pickSecret = async (row: number) => {
    const n = await newSecret(p.ctx, name(), edit.draft().env.find((e) => e.key === row)?.name ?? "")
    if (!n) return
    await secrets.reload()
    setEnvSecret(edit, row, n)
  }

  const heading = () => {
    switch (s.step()) {
      case "basics":
        return "Name it and pick its host"
      case "image":
        return "What does it run?"
      case "ports":
        return "Ports"
      case "volumes":
        return "Volumes"
      case "env":
        return "Environment"
      case "review":
        return `Make ${name()}?`
      case "progress": {
        const j = job.state()?.job
        if (!j || !jobDone(j.state)) return `Deploying ${name()}`
        return j.state === "succeeded" ? `${name()} is deployed` : `${name()} was not deployed`
      }
    }
  }
  const next = (f: () => void) => (
    <Button variant="primary" busy={s.busy()} onClick={() => void f()}>
      Next
    </Button>
  )
  const footer = () => {
    switch (s.step()) {
      case "basics":
        return next(nextFromBasics)
      case "image":
        return next(() => nextChecked(imageProblems))
      case "ports":
        return next(() => nextChecked(portProblems))
      case "volumes":
        return next(() => nextChecked(mountProblems))
      case "env":
        return next(() => nextChecked(envProblems))
      case "review":
        return (
          <>
            <Button busy={s.busy()} onClick={() => void create(false)}>
              Create
            </Button>
            <Button variant="primary" busy={s.busy()} onClick={() => void create(true)}>
              Create and deploy
            </Button>
          </>
        )
      case "progress":
        return (
          <>
            <Show when={deployJob()}>
              {(j) => (
                <Button
                  onClick={() => {
                    const id = j().id
                    close()
                    p.ctx.ui.nav.open({ kind: k.job, id, label: j().kind })
                  }}
                >
                  Open the job
                </Button>
              )}
            </Show>
            <Show when={made()}>
              {(svc) => (
                <Button variant="primary" onClick={() => openService(svc())}>
                  Open the service
                </Button>
              )}
            </Show>
          </>
        )
    }
  }
  const spec = createMemo(() => toSpec(edit.draft()))

  return (
    <Flow
      open={p.open}
      onClose={close}
      title="New service"
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      footer={footer()}
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.step() === "basics"}>
          <TextField label="Name" required mono value={name()} error={nameError()} onChange={setName} />
          <Loading data={hosts} what="the hosts">
            {(list) => (
              <Show when={list.length} fallback={<Empty title="No host runs Docker">Apply docker/engine to a host first.</Empty>}>
                <div class="sp-field">
                  <span class="sp-field__label">Host</span>
                  <For each={list}>
                    {(h) => (
                      <Choice
                        title={h.name}
                        text={h.state === "online" ? h.address : h.state}
                        pressed={host() === h.id}
                        onPick={() => setHost(h.id)}
                      />
                    )}
                  </For>
                </div>
              </Show>
            )}
          </Loading>
        </Match>
        <Match when={s.step() === "image"}>
          <ImageEditor edit={edit} />
        </Match>
        <Match when={s.step() === "ports"}>
          <PortsEditor edit={edit} />
        </Match>
        <Match when={s.step() === "volumes"}>
          <VolumesEditor edit={edit} volumes={volumes.value() ?? []} />
        </Match>
        <Match when={s.step() === "env"}>
          <EnvEditor
            edit={edit}
            secrets={secrets.value()}
            onNewSecret={secrets.value() ? (r) => void pickSecret(r) : undefined}
          />
        </Match>
        <Match when={s.step() === "review"}>
          <SpecSummary name={name()} host={hostName(host())} spec={spec()} />
        </Match>
        <Match when={s.step() === "progress"}>
          <JobProgress job={job.state()} />
        </Match>
      </Switch>
    </Flow>
  )
}

/** A spec in a few lines. */
function SpecSummary(p: { name?: string; host?: string; spec: ServiceSpec }) {
  const list = (xs: string[]) =>
    xs.length ? (
      <div>
        {xs.map((x) => (
          <div class="sp-mono">{x}</div>
        ))}
      </div>
    ) : (
      "none"
    )
  return (
    <Props
      items={[
        ...(p.name !== undefined ? [{ label: "Name", value: p.name }] : []),
        ...(p.host !== undefined ? [{ label: "Host", value: p.host }] : []),
        ...(p.spec.compose !== undefined
          ? [{ label: "Compose", value: "its own file" }]
          : [{ label: "Image", value: `${p.spec.image}${p.spec.digest ? `@${p.spec.digest}` : ""}`, mono: true }]),
        ...(p.spec.command.length ? [{ label: "Command", value: p.spec.command.join(" "), mono: true }] : []),
        { label: "Ports", value: list(p.spec.ports.map(portText)) },
        { label: "Volumes", value: list(p.spec.mounts.map(mountText)) },
        { label: "Environment", value: list(p.spec.env.map(envText)) },
      ]}
    />
  )
}

// ---------------------------------------------------------------------------------------------------------------
// Deploying
// ---------------------------------------------------------------------------------------------------------------

/** What a deploy dialog does: offer one just saved, deploy a revision, or roll back to one. */
type DeployMode = "saved" | "deploy" | "rollback"

/** Deploying a revision: first the offer, then the job, followed until it ends. */
function DeployDialog(p: { ctx: Ctx; service: Service; revision: number; mode: DeployMode; onClose: () => void }) {
  const k = kinds(p.ctx.ns)
  const act = useAction(p.ctx)
  const job = followJob(p.ctx)
  const [ref, setRef] = createSignal<JobRef>()
  const go = () =>
    act.run(p.mode === "rollback" ? "Rolling back" : "Deploying", async () => {
      const j =
        p.mode === "rollback"
          ? await p.ctx.api.services.rollback(p.service.id, p.revision)
          : await p.ctx.api.services.deploy(p.service.id, p.revision)
      setRef(j)
      job.start(j.id)
    })
  const running = () => {
    const j = job.state()?.job
    return !!ref() && !(j && jobDone(j.state))
  }
  const close = () => {
    const j = ref()
    if (j && running()) started(p.ctx, `Deploying ${p.service.name}`, j)
    p.onClose()
  }
  const title = () => {
    const j = job.state()?.job
    const r = p.revision
    if (!ref())
      return p.mode === "saved"
        ? `Saved revision ${r}. Deploy it now?`
        : p.mode === "rollback"
          ? `Roll back to revision ${r}?`
          : `Deploy revision ${r}?`
    if (!j || !jobDone(j.state)) return `Deploying revision ${r}`
    return j.state === "succeeded" ? `Revision ${r} is deployed` : `Revision ${r} was not deployed`
  }
  return (
    <Dialog
      open
      size={ref() ? "md" : "sm"}
      title={title()}
      onClose={close}
      footer={
        <Show
          when={ref()}
          fallback={
            <>
              <Button onClick={close}>{p.mode === "saved" ? "Later" : "Cancel"}</Button>
              <Button variant="primary" busy={act.busy()} onClick={() => void go()}>
                {p.mode === "saved" ? "Deploy now" : p.mode === "rollback" ? "Roll back" : "Deploy"}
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
      <Show when={ref()}>
        <JobProgress job={job.state()} />
      </Show>
    </Dialog>
  )
}

/** The actions on a service, for its menu: deploy the latest, start, stop, restart, rename, remove. */
function serviceActions(
  ctx: Ctx,
  svc: Service,
  o: { act: ReturnType<typeof useAction>; deploy: () => void; changed: () => void; removed?: () => void },
) {
  const manage = atLeast(svc.level, "manage")
  const job = (what: string, f: () => Promise<JobRef>) =>
    void o.act.run(what, async () => {
      started(ctx, `${what} ${svc.name}`, await f())
      o.changed()
    })
  const rename = async () => {
    const name = await ctx.ui.prompt<string>({
      title: `Rename ${svc.name}`,
      field: { key: "name", kind: "text", title: "Name", required: true, mono: true },
      value: svc.name,
      confirm: "Rename",
    })
    if (!name || name === svc.name) return
    await o.act.run("Renaming", async () => {
      await ctx.api.services.rename(svc.id, String(name))
      o.changed()
    })
  }
  const remove = async () => {
    const ok = await ctx.ui.confirm({
      title: `Remove ${svc.name}?`,
      body: "Its containers and revisions go. Volumes marked keep stay.",
      confirm: "Remove",
      danger: true,
    })
    if (ok)
      await o.act.run("Removing", async () => {
        started(ctx, `Removing ${svc.name}`, await ctx.api.services.remove(svc.id))
        o.removed?.()
        o.changed()
      })
  }
  return [
    { label: "Deploy", icon: "refresh", disabled: !manage, run: () => o.deploy() },
    {
      label: "Start",
      disabled: !manage || svc.state === "running",
      run: () => job("Starting", () => ctx.api.services.start(svc.id)),
    },
    {
      label: "Stop",
      disabled: !manage || svc.state === "stopped" || svc.state === "draft",
      run: () => job("Stopping", () => ctx.api.services.stop(svc.id)),
    },
    {
      label: "Restart",
      disabled: !manage || svc.state === "draft",
      run: () => job("Restarting", () => ctx.api.services.restart(svc.id)),
    },
    { label: "Rename", disabled: !manage, run: () => void rename() },
    { label: "Remove", icon: "trash", danger: true, disabled: !manage, run: () => void remove() },
  ]
}

/** The revision deployed against the latest. */
function RevisionCell(p: { svc: Service }) {
  return (
    <Show when={p.svc.deployed} fallback={<Badge>{`r${p.svc.revision} not deployed`}</Badge>}>
      {(d) => (
        <span>
          {`r${d().revision}`}
          <Show when={!d().ok}>
            {" "}
            <Badge tone="danger">failed</Badge>
          </Show>
          <Show when={d().revision !== p.svc.revision}>
            {" "}
            <Badge tone="warn">{`r${p.svc.revision} saved`}</Badge>
          </Show>
        </span>
      )}
    </Show>
  )
}

function ServiceStateCell(p: { svc: Service }) {
  return (
    <span>
      <State tone={serviceTone(p.svc.state)}>{p.svc.state}</State>
      <Show when={p.svc.problem}>
        {(x) => (
          <>
            {" "}
            <Badge tone="danger">{x().message}</Badge>
          </>
        )}
      </Show>
    </span>
  )
}

/**
 * The deploy dialog of a list or a page, kept outside what reloads: Loading draws its content again with each value,
 * which would start a dialog under way afresh.
 */
function useDeploy(ctx: Ctx, onChanged: () => void) {
  const [deploying, setDeploying] = createSignal<Service>()
  const view = () => (
    <Show when={deploying()} keyed>
      {(s) => (
        <DeployDialog
          ctx={ctx}
          service={s}
          revision={s.revision}
          mode="deploy"
          onClose={() => {
            setDeploying(undefined)
            onChanged()
          }}
        />
      )}
    </Show>
  )
  return { open: (s: Service) => setDeploying(s), view }
}

/** Services in a table, opened by id. */
function ServicesTable(p: {
  ctx: Ctx
  rows: readonly Service[]
  hostName?: (id: string) => string
  onChanged: () => void
  onDeploy: (s: Service) => void
  empty: any
}) {
  const k = kinds(p.ctx.ns)
  const act = useAction(p.ctx)
  const open = (s: Service) => p.ctx.ui.nav.open({ kind: k.service, id: s.id, label: s.name })
  return (
    <Table
      rows={p.rows}
      key={(s: Service) => s.id}
      onOpen={open}
      columns={[
        { key: "name", title: "Name", sortable: true },
        ...(p.hostName ? [{ key: "host", title: "Host", sortable: true, value: (s: Service) => p.hostName!(s.host) }] : []),
        { key: "image", title: "Image", render: (s: Service) => <span class="sp-mono">{s.image}</span> },
        { key: "state", title: "State", render: (s: Service) => <ServiceStateCell svc={s} /> },
        { key: "revision", title: "Revision", render: (s: Service) => <RevisionCell svc={s} /> },
        { key: "updatedAt", title: "Changed", value: (s: Service) => ago(s.updatedAt) },
      ]}
      menu={(s: Service) => [
        { label: "Open", run: () => open(s) },
        ...serviceActions(p.ctx, s, { act, deploy: () => p.onDeploy(s), changed: p.onChanged }),
      ]}
      empty={p.empty}
    />
  )
}

/** The services the caller may view, kept for the place's records and count. */
export function servicesStore(ctx: Ctx) {
  const [list, setList] = createSignal<Service[]>()
  return {
    list,
    set: (v: Service[]) => setList(() => v),
    reload: () =>
      ctx.api.services
        .list()
        .then((v) => setList(() => v))
        .catch(() => {}),
  }
}

/** The Services place: every service the caller may view, by host. */
export function servicesPlace(ctx: Ctx, store?: ReturnType<typeof servicesStore>) {
  return function Services() {
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const [host, setHost] = createSignal("")
    const services = load(async () => {
      const v = await ctx.api.services.list()
      store?.set(v)
      return v
    })
    const hosts = load(() => (ctx.api.has("rookery.hosts") ? ctx.api.hosts.list() : Promise.resolve([] as HostInfo[])))
    const timer = setInterval(() => void services.reload(), SERVICES_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    const [making, setMaking] = createSignal(false)
    const deploy = useDeploy(ctx, () => void services.reload())
    const hostName = (id: string) => hosts.value()?.find((h) => h.id === id)?.name ?? id.slice(0, 8)
    const hostOptions = () => {
      const ids = new Set((services.value() ?? []).map((s) => s.host))
      for (const h of hosts.value() ?? []) if (hasDocker(ctx, h.id)) ids.add(h.id)
      return [
        { value: "", label: "All hosts" },
        ...[...ids].map((id) => ({ value: id, label: hostName(id) })).sort((a, b) => a.label.localeCompare(b.label)),
      ]
    }
    return (
      <Page label="Services">
        <Section
          title="Services"
          end={
            <>
              <Control
                id="services-host"
                spec={{ key: "host", kind: "enum", title: "Host", required: true, options: hostOptions() }}
                value={host()}
                onChange={(v) => setHost(String(v ?? ""))}
              />
              <Button variant="primary" icon="plus" onClick={() => setMaking(true)}>
                New service
              </Button>
            </>
          }
        >
          <Loading data={services} what="the services">
            {(list) => (
              <ServicesTable
                ctx={ctx}
                rows={host() ? list.filter((s) => s.host === host()) : list}
                hostName={hostName}
                onChanged={() => void services.reload()}
                onDeploy={deploy.open}
                empty={<Empty title="No services">Make one to run a container on a host with Docker.</Empty>}
              />
            )}
          </Loading>
        </Section>
        {deploy.view()}
        <NewServiceFlow ctx={ctx} open={making()} onClose={() => setMaking(false)} onMade={() => void services.reload()} />
      </Page>
    )
  }
}

/** A host's Services tab: its services, and making one there. */
export function hostServicesView(ctx: Ctx) {
  return function HostServices(p: { target: Ref }) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const services = load(() => ctx.api.services.list({ host: id }))
    const timer = setInterval(() => void services.reload(), SERVICES_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    const [making, setMaking] = createSignal(false)
    const deploy = useDeploy(ctx, () => void services.reload())
    return (
      <Page label="Host services">
        <Section
          title="Services"
          end={
            <Button variant="primary" icon="plus" disabled={!hasDocker(ctx, id)} onClick={() => setMaking(true)}>
              New service
            </Button>
          }
        >
          <Show when={hasDocker(ctx, id) || services.value()?.length} fallback={<NoDocker />}>
            <Loading data={services} what="the services">
              {(list) => (
                <ServicesTable
                  ctx={ctx}
                  rows={list.filter((s) => s.host === id)}
                  onChanged={() => void services.reload()}
                  onDeploy={deploy.open}
                  empty={<Empty title="No services" />}
                />
              )}
            </Loading>
          </Show>
        </Section>
        {deploy.view()}
        <NewServiceFlow
          ctx={ctx}
          open={making()}
          host={id}
          onClose={() => setMaking(false)}
          onMade={() => void services.reload()}
        />
      </Page>
    )
  }
}

export function NoDocker() {
  return <Empty title="No Docker on this host">Apply docker/engine in its profile to run services.</Empty>
}

// ---------------------------------------------------------------------------------------------------------------
// A service's views
// ---------------------------------------------------------------------------------------------------------------

type Target = { target: Ref }

export function serviceViews(ctx: Ctx, places: { services: string }) {
  const k = kinds(ctx.ns)
  const volumesView = `${ctx.ns}.host.volumes`
  const openVolumes = (host: string, label?: string) =>
    ctx.ui.nav.open({ kind: k.host, id: host, label: label ?? "Host" }, { view: volumesView })

  function ServiceOverview(p: Target) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const act = useAction(ctx)
    const svc = load(() => ctx.api.services.get(id))
    const [statusError, setStatusError] = createSignal<string>()
    const status = load(async () => {
      try {
        const st = await ctx.api.services.status(id)
        setStatusError(undefined)
        return st
      } catch (e) {
        setStatusError(describe(e))
        return undefined as ServiceStatus | undefined
      }
    })
    const host = load(async () => {
      const s = svc.value() ?? (await ctx.api.services.get(id))
      return ctx.api.has("rookery.hosts") ? await ctx.api.hosts.get(s.host).catch(() => undefined) : undefined
    })
    const spec = load(async () => {
      const s = svc.value() ?? (await ctx.api.services.get(id))
      return (await ctx.api.services.revision(id, s.deployed?.revision ?? s.revision)).spec
    })
    const timer = setInterval(() => {
      void svc.reload()
      void status.reload()
    }, SERVICES_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    const changed = () => {
      void svc.reload()
      void status.reload()
    }
    const deploy = useDeploy(ctx, changed)
    const address = (port: ServiceStatus["containers"][number]["ports"][number]) => {
      const a = port.address
      const at = !a || a === "0.0.0.0" || a === "::" ? (host.value()?.address ?? a ?? "") : a
      return `${at.includes(":") ? `[${at}]` : at}:${port.host ?? port.container}`
    }
    return (
      <Page label="Service overview">
        <Loading data={svc} what="the service">
          {(s) => (
            <>
              <Section
                title="Service"
                sub={<ServiceStateCell svc={s} />}
                end={
                  <Menu
                    label="Service actions"
                    items={serviceActions(ctx, s, {
                      act,
                      deploy: () => deploy.open(s),
                      changed,
                      removed: () => ctx.ui.nav.go(places.services),
                    })}
                  />
                }
              >
                <Props
                  items={[
                    {
                      label: "Host",
                      value: (
                        <button
                          type="button"
                          class="sp-link"
                          onClick={() => ctx.ui.nav.open({ kind: k.host, id: s.host, label: host.value()?.name })}
                        >
                          {host.value()?.name ?? s.host}
                        </button>
                      ),
                    },
                    { label: "Image", value: s.image, mono: true },
                    {
                      label: "Deployed",
                      value: s.deployed
                        ? `revision ${s.deployed.revision}, ${when(s.deployed.at)}${s.deployed.ok ? "" : ", failed"}`
                        : "never",
                    },
                    { label: "Latest", value: `revision ${s.revision}` },
                  ]}
                />
                <Show when={s.deployed?.revision !== s.revision && atLeast(s.level, "manage")}>
                  <Callout
                    tone="info"
                    actions={
                      <Button size="sm" variant="primary" onClick={() => deploy.open(s)}>
                        Deploy
                      </Button>
                    }
                  >
                    {`Revision ${s.revision} is not deployed.`}
                  </Callout>
                </Show>
              </Section>
            </>
          )}
        </Loading>
        {deploy.view()}
        <Section title="Containers" end={<IconButton icon="refresh" label="Refresh" onClick={() => void status.reload()} />}>
          <Show when={statusError()}>{(e) => <Callout tone="warn">{e()}</Callout>}</Show>
          <Show when={status.value()?.problem}>{(f) => <Callout tone="warn">{f().message}</Callout>}</Show>
          <Table
            rows={status.value()?.containers ?? []}
            key={(c: Container) => c.id || c.name}
            columns={[
              { key: "name", title: "Container", render: (c: Container) => <span class="sp-mono">{c.name}</span> },
              {
                key: "state",
                title: "State",
                render: (c: Container) => <State tone={containerTone(c)}>{containerText(c)}</State>,
              },
              { key: "status", title: "Status" },
              {
                key: "ports",
                title: "Ports",
                render: (c: Container) => (
                  <span class="rk-stack rk-stack--tight">
                    <For each={c.ports.filter((x) => x.host !== undefined)}>
                      {(x) => (
                        <span class="rk-row rk-row--snug">
                          <span class="sp-mono">{`${address(x)}/${x.protocol}`}</span>
                          <IconButton
                            icon="copy"
                            size="sm"
                            label={`Copy ${address(x)}`}
                            onClick={() => void copyText(address(x))}
                          />
                        </span>
                      )}
                    </For>
                  </span>
                ),
              },
            ]}
            empty={<Empty title="No containers">{svc.value()?.deployed ? "" : "Deploy it to start one."}</Empty>}
          />
        </Section>
        <Show when={spec.value()?.mounts.length}>
          <Section title="Volumes">
            <Rows
              items={spec.value()!.mounts.map((m, i) => ({
                id: String(i),
                label: <span class="sp-mono">{mountText(m)}</span>,
                sub: m.kind,
                onOpen: m.kind === "named" && svc.value() ? () => openVolumes(svc.value()!.host, host.value()?.name) : undefined,
              }))}
            />
          </Section>
        </Show>
      </Page>
    )
  }

  /** The spec editor, once the service and its latest revision are loaded. */
  function SettingsEditor(p: { svc: Service; rev: Revision; onSaved: () => void }) {
    const act = useAction(ctx)
    const [base, setBase] = createSignal(p.rev.revision)
    const [name, setName] = createSignal(p.svc.name)
    const [nameError, setNameError] = createSignal<string>()
    const [dirty, setDirty] = createSignal(false)
    const [offer, setOffer] = createSignal<number>()
    const [svc, setSvc] = createSignal(p.svc)
    const edit = draftEdit(fromSpec(p.rev.spec), () => setDirty(true))
    const secrets = loadSecrets(ctx)
    const volumes = load(() => ctx.api.volumes.list(p.svc.host).catch(() => [] as Volume[]))
    const manage = () => atLeast(p.svc.level, "manage")
    const discard = () => {
      edit.set(fromSpec(p.rev.spec))
      setName(svc().name)
      setNameError(undefined)
      setDirty(false)
    }
    const save = () =>
      act.run("Saving", async () => {
        const n = name().trim()
        const bad = nameProblem(n)
        setNameError(bad)
        edit.showAll()
        const found = draftProblems(edit.draft())
        if (bad || Object.keys(found).length) {
          const count = Object.keys(found).length + (bad ? 1 : 0)
          ctx.ui.toast({ title: `${count} problem${count === 1 ? "" : "s"} to fix`, tone: "danger" })
          return
        }
        await makeVolumes(ctx, p.svc.host, edit.draft())
        if (n !== svc().name) setSvc(await ctx.api.services.rename(p.svc.id, n))
        const rev = await ctx.api.services.put(p.svc.id, base(), toSpec(edit.draft()))
        setBase(rev.revision)
        edit.set(fromSpec(rev.spec))
        setDirty(false)
        setOffer(rev.revision)
        void volumes.reload()
      })
    const pickSecret = async (row: number) => {
      const n = await newSecret(ctx, p.svc.name, edit.draft().env.find((e) => e.key === row)?.name ?? "")
      if (!n) return
      await secrets.reload()
      setEnvSecret(edit, row, n)
    }
    return (
      <>
        <Section title="Service" sub={`Revision ${base()}`}>
          <TextField
            label="Name"
            required
            mono
            value={name()}
            error={nameError()}
            onChange={(v) => {
              setName(v)
              setDirty(true)
            }}
          />
          <ImageEditor edit={edit} entrypoint />
        </Section>
        <Section title="Ports">
          <PortsEditor edit={edit} />
        </Section>
        <Section
          title="Volumes"
          end={
            <Button size="sm" onClick={() => openVolumes(p.svc.host)}>
              Host volumes
            </Button>
          }
        >
          <VolumesEditor edit={edit} volumes={volumes.value() ?? []} />
        </Section>
        <Section title="Environment">
          <EnvEditor
            edit={edit}
            secrets={secrets.value()}
            onNewSecret={secrets.value() ? (r) => void pickSecret(r) : undefined}
          />
        </Section>
        <Section title="Files">
          <FilesEditor edit={edit} />
        </Section>
        <Section title="Runtime">
          <RuntimeEditor edit={edit} />
        </Section>
        <Section title="Advanced">
          <ComposeEditor edit={edit} />
        </Section>
        <Show when={dirty()}>
          <div class="sp-savebar">
            <span class="sp-muted" data-app-msg>
              Unsaved changes
            </span>
            <Button onClick={discard}>Discard</Button>
            <Button variant="primary" busy={act.busy()} disabled={!manage()} onClick={() => void save()}>
              Save
            </Button>
          </div>
        </Show>
        <Show when={offer()} keyed>
          {(r) => (
            <DeployDialog
              ctx={ctx}
              service={svc()}
              revision={r}
              mode="saved"
              onClose={() => {
                setOffer(undefined)
                p.onSaved()
              }}
            />
          )}
        </Show>
      </>
    )
  }

  function ServiceSettings(p: Target) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const data = load(async () => {
      const svc = await ctx.api.services.get(id)
      return { svc, rev: await ctx.api.services.revision(id, svc.revision) }
    })
    return (
      <Page label="Service settings">
        <Loading data={data} what="the settings">
          {(d) => <SettingsEditor svc={d.svc} rev={d.rev} onSaved={() => undefined} />}
        </Loading>
      </Page>
    )
  }

  function ServiceRevisions(p: Target) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const data = load(async () => {
      const [svc, revs] = await Promise.all([ctx.api.services.get(id), ctx.api.services.revisions(id)])
      return { svc, revs: [...revs].sort((a, b) => b.revision - a.revision) }
    })
    const [deploying, setDeploying] = createSignal<{ svc: Service; revision: number; mode: DeployMode }>()
    return (
      <Page label="Service revisions">
        <Section title="Revisions" end={<IconButton icon="refresh" label="Refresh" onClick={() => void data.reload()} />}>
          <Loading data={data} what="the revisions">
            {(d) => {
              const deployed = d.svc.deployed?.ok ? d.svc.deployed.revision : undefined
              const manage = atLeast(d.svc.level, "manage")
              return (
                <Table
                  rows={d.revs}
                  key={(r: Revision) => String(r.revision)}
                  columns={[
                    {
                      key: "revision",
                      title: "Revision",
                      render: (r: Revision) => (
                        <span>
                          {`r${r.revision}`}
                          <Show when={r.revision === deployed}>
                            {" "}
                            <Badge tone="ok">deployed</Badge>
                          </Show>
                          <Show when={r.revision === d.svc.revision && r.revision !== deployed}>
                            {" "}
                            <Badge tone="info">latest</Badge>
                          </Show>
                        </span>
                      ),
                    },
                    { key: "at", title: "Saved", value: (r: Revision) => ago(r.at) },
                    { key: "by", title: "By", value: (r: Revision) => usePeople(ctx)(r.by) },
                    {
                      key: "changes",
                      title: "Changes",
                      value: (r: Revision) => {
                        const i = d.revs.indexOf(r)
                        const prev = d.revs[i + 1]
                        return r.note || (prev ? specChanges(prev.spec, r.spec) : r.revision === 1 ? "first" : "")
                      },
                    },
                    {
                      key: "action",
                      title: "",
                      align: "end",
                      render: (r: Revision) => (
                        <Show when={r.revision !== deployed} fallback={<span />}>
                          <Button
                            size="sm"
                            disabled={!manage}
                            onClick={() =>
                              setDeploying({
                                svc: d.svc,
                                revision: r.revision,
                                mode: deployed !== undefined && r.revision < deployed ? "rollback" : "deploy",
                              })
                            }
                          >
                            {deployed !== undefined && r.revision < deployed ? "Roll back" : "Deploy"}
                          </Button>
                        </Show>
                      ),
                    },
                  ]}
                  empty={<Empty title="No revisions" />}
                />
              )
            }}
          </Loading>
        </Section>
        <Show when={deploying()} keyed>
          {(x) => (
            <DeployDialog
              ctx={ctx}
              service={x.svc}
              revision={x.revision}
              mode={x.mode}
              onClose={() => {
                setDeploying(undefined)
                void data.reload()
              }}
            />
          )}
        </Show>
      </Page>
    )
  }

  function ServiceLogs(p: Target) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const [lines, setLines] = createSignal<LogItem[]>([])
    const [follow, setFollow] = createSignal(true)
    const [tail, setTail] = createSignal(200)
    const [error, setError] = createSignal<string>()
    const [live, setLive] = createSignal(false)
    let call: ReturnType<typeof ctx.api.services.logs> | undefined
    const stop = () => {
      call?.cancel()
      call = undefined
      setLive(false)
    }
    const start = () => {
      stop()
      setLines([])
      setError(undefined)
      const c = ctx.api.services.logs(id, tail(), follow())
      call = c
      setLive(true)
      void (async () => {
        try {
          for await (const item of c as AsyncIterable<LogItem>) {
            if (call !== c) return
            setLines((l) => [...l, item].slice(-2000))
          }
        } catch (e) {
          if (call === c && !(e instanceof RpcError && e.code === Code.cancelled)) setError(describe(e))
        }
        if (call === c) setLive(false)
      })()
    }
    start()
    onCleanup(stop)
    const containers = createMemo(() => new Set(lines().map((l) => container(l))))
    const line = (l: LogItem) => {
      const c = container(l)
      return containers().size > 1 && c ? `${c} | ${l.text}` : l.text
    }
    return (
      <Page label="Service logs">
        <Section
          title="Logs"
          sub={
            <State tone={live() ? (follow() ? "info" : "neutral") : "neutral"}>
              {live() ? (follow() ? "following" : "reading") : "ended"}
            </State>
          }
          end={
            <>
              <Control
                id="service-logs-tail"
                spec={{
                  key: "tail",
                  kind: "enum",
                  title: "Lines",
                  required: true,
                  options: ["100", "200", "1000", "5000"].map((v) => ({ value: v, label: `Last ${v}` })),
                }}
                value={String(tail())}
                onChange={(v) => {
                  setTail(Number(v))
                  start()
                }}
              />
              <Control
                id="service-logs-follow"
                spec={{
                  key: "follow",
                  kind: "enum",
                  segmented: true,
                  title: "Follow",
                  required: true,
                  options: [
                    { value: "follow", label: "Follow" },
                    { value: "once", label: "Once" },
                  ],
                }}
                value={follow() ? "follow" : "once"}
                onChange={(v) => {
                  setFollow(v === "follow")
                  start()
                }}
              />
              <IconButton icon="refresh" label="Read again" onClick={() => start()} />
            </>
          }
        >
          <Show when={error()}>{(e) => <Callout tone="warn">{e()}</Callout>}</Show>
          <LogViewer
            title="Lines"
            entries={lines().map((l) => ({ id: l.seq, text: line(l), at: l.at, level: l.level }))}
            wrap
            height="65vh"
            empty={live() ? "Waiting for lines…" : "No lines."}
          />
        </Section>
      </Page>
    )
  }

  function ServiceTerminal(p: Target) {
    const id = p.target.id
    if (!ctx.api.has("rookery.services")) return <Missing facet="rookery.services" what="Services" />
    const act = useAction(ctx)
    const status = load(() => ctx.api.services.status(id).catch(() => undefined as ServiceStatus | undefined))
    const [container, setContainer] = createSignal("")
    const [session, setSession] = createSignal<{ host: string; id: string }>()
    const running = () => (status.value()?.containers ?? []).filter((c) => c.state === "running")
    const close = async () => {
      const s = session()
      setSession(undefined)
      if (s)
        await ctx.api
          .host(s.host)
          .close(s.id)
          .catch(() => undefined)
    }
    const open = () =>
      act.run("Opening a shell", async () => {
        await close()
        const t = await ctx.api.services.terminal(id, container() || undefined)
        const h = ctx.api.host(t.host)
        if (!h.reachable()) throw new RpcError(Code.unavailable, "the host is not connected")
        const s = await h.open({ kind: "terminal", command: t.command, size: { cols: 120, rows: 32 }, title: t.container })
        setSession({ host: t.host, id: s.id })
      })
    onCleanup(() => void close())
    return (
      <Page label="Service terminal">
        <Section
          title="Terminal"
          end={
            <>
              <Show when={running().length > 1}>
                <Control
                  id="service-terminal-container"
                  spec={{
                    key: "container",
                    kind: "enum",
                    title: "Container",
                    required: true,
                    options: [{ value: "", label: "First running" }, ...running().map((c) => ({ value: c.name }))],
                  }}
                  value={container()}
                  onChange={(v) => setContainer(String(v ?? ""))}
                />
              </Show>
              <Show when={session()}>
                <Button size="sm" onClick={() => void close()}>
                  Close
                </Button>
              </Show>
              <Button size="sm" variant="primary" busy={act.busy()} onClick={() => void open()}>
                {session() ? "New shell" : "Open a shell"}
              </Button>
            </>
          }
        >
          <Show when={session()} keyed fallback={<Empty title="No shell open" />}>
            {(s) => <Terminal ctx={ctx} host={s.host} session={s.id} />}
          </Show>
        </Section>
      </Page>
    )
  }

  return { ServiceOverview, ServiceSettings, ServiceRevisions, ServiceLogs, ServiceTerminal }
}

/** The container a log line names, from its fields. */
function container(l: LogItem): string {
  const f = l.fields
  if (!f) return ""
  const v = fromValue(f.container ?? f.service)
  return typeof v === "string" ? v : ""
}
