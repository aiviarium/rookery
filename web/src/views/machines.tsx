// Machines and the provisioners that make them: rookery.resources and rookery.provisioners (phase 5a). A machine
// made with a host joins the mesh by itself, through the engine, and is applied; no SSH is involved.

import { Badge, Button, Callout, Dialog, Empty, Form, State, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, onCleanup, Show } from "solid-js"
import type {
  HostType,
  JobRef,
  KindInfo,
  ProvisionerInfo,
  ProvisionerState,
  ProvisionerType,
  Resource,
  ResourceState,
} from "../api"
import { ago, argumentDefaults, argumentFields, argumentValues, atLeast, validHostName, when } from "../format"
import { load } from "../load"
import { fromValue, show } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"

/** How often the machine list is read again while it is shown: their jobs move it on. */
export const MACHINES_EVERY_MS = 5_000

export const resourceTone = (s: ResourceState) =>
  s === "running" ? "ok" : s === "pending" ? "info" : s === "failed" ? "danger" : s === "stopped" ? "neutral" : "warn"

export const healthTone = (s: ProvisionerState | undefined) =>
  s === "ready" ? "ok" : s === "degraded" ? "warn" : s === undefined ? "neutral" : "danger"

/** The kind a machine dialog makes: machine when the provisioner makes hosts' machines, else its first kind. */
export function machineKind(t: ProvisionerType | undefined): KindInfo | undefined {
  const ks = t?.description.kinds ?? []
  return ks.find((k) => k.kind === "machine") ?? ks[0]
}

function started(ctx: Ctx, what: string, j: JobRef) {
  const k = kinds(ctx.ns)
  ctx.ui.toast({
    title: what,
    description: "It runs as a job.",
    tone: "info",
    action: { label: "Follow", run: () => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
  })
}

/** The dialog that makes a machine with one provisioner, from the arguments of its kind. */
function MakeMachine(p: {
  ctx: Ctx
  provisioners: ProvisionerInfo[]
  types: ProvisionerType[]
  open: boolean
  onClose: () => void
  onMade: () => void
}) {
  const usable = () => p.provisioners.filter((x) => atLeast(x.level, "use"))
  const [chosen, setChosen] = createSignal<string>()
  const prov = () => usable().find((x) => x.id === (chosen() ?? usable()[0]?.id))
  const type = () => p.types.find((t) => t.facet === prov()?.facet)
  const kind = () => machineKind(type())
  return (
    <Dialog open={p.open} onClose={p.onClose} title="Make a machine" description="A host's machine joins the mesh by itself">
      <Show when={usable().length} fallback={<Empty title="No provisioner you may use">Add one under Provisioners.</Empty>}>
        <Form
          fields={[
            {
              key: "provisioner",
              kind: "enum",
              title: "Provisioner",
              required: true,
              options: usable().map((x) => ({ value: x.id, label: `${x.name} (${x.type})` })),
            },
          ]}
          value={{ provisioner: prov()?.id }}
          submit="Choose"
          onSubmit={(v) => {
            setChosen(String(v.provisioner))
          }}
        />
        <Show when={prov()} keyed>
          {(pv) => (
            <Show when={kind()} fallback={<Callout tone="warn">{pv.name} says nothing about what it makes.</Callout>}>
              {(k) => (
                <Form
                  fields={[
                    { key: "name", kind: "text", title: "Name", required: true, help: "The machine's, and its host's" },
                    {
                      key: "hostType",
                      kind: "enum",
                      title: "Host",
                      required: true,
                      segmented: true,
                      help: "What it becomes: a node or a workstation is applied too; none makes the machine only",
                      options: [
                        { value: "managed", label: "Managed" },
                        { value: "node", label: "Node" },
                        { value: "workstation", label: "Workstation" },
                        { value: "none", label: "None" },
                      ],
                    },
                    ...argumentFields(k().arguments),
                  ]}
                  value={{ hostType: "managed", ...argumentDefaults(k().arguments) }}
                  submit="Make it"
                  onSubmit={async (v) => {
                    const name = String(v.name ?? "").trim()
                    if (!validHostName(name))
                      throw new Error("A machine's name is 1 to 63 letters, digits and -, not starting with -.")
                    const ht = String(v.hostType)
                    const made = await p.ctx.api.resources.create({
                      name,
                      kind: k().kind,
                      provisioner: pv.id,
                      arguments: argumentValues(k().arguments, v),
                      host: ht === "none" ? undefined : { name, type: ht as HostType, features: [], labels: {} },
                    })
                    started(p.ctx, `Making ${name}`, made.job)
                    p.onMade()
                    p.onClose()
                  }}
                />
              )}
            </Show>
          )}
        </Show>
      </Show>
    </Dialog>
  )
}

export function machinesPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Machines() {
    if (!ctx.api.has("rookery.resources")) return <Missing facet="rookery.resources" what="Machines" />
    const machines = load(() => ctx.api.resources.list())
    const provs = load(() => (ctx.api.has("rookery.provisioners") ? ctx.api.provisioners.list() : Promise.resolve([])))
    const types = load(() => (ctx.api.has("rookery.provisioners") ? ctx.api.provisioners.types() : Promise.resolve([])))
    const timer = setInterval(() => void machines.reload(), MACHINES_EVERY_MS)
    onCleanup(() => clearInterval(timer))
    const act = useAction(ctx)
    const [making, setMaking] = createSignal(false)
    const [output, setOutput] = createSignal<{ name: string; text: string }>()
    const provName = (id: string) => provs.value()?.find((x) => x.id === id)?.name ?? id.slice(0, 8)
    const power = (r: Resource, state: "running" | "stopped") =>
      void act.run(state === "running" ? "Starting" : "Stopping", async () => {
        started(ctx, `${state === "running" ? "Starting" : "Stopping"} ${r.name}`, await ctx.api.resources.setPower(r.id, state))
        await machines.reload()
      })
    const destroy = async (r: Resource) => {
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
          started(ctx, `Deleting ${r.name}`, await ctx.api.resources.destroy(r.id))
          await machines.reload()
        })
    }
    const exec = async (r: Resource) => {
      const command = await ctx.ui.prompt<string>({
        title: `Run a command in ${r.name}`,
        body: "As root, through the engine, with sh -c.",
        field: { key: "command", kind: "text", title: "Command", required: true, mono: true },
        confirm: "Run",
      })
      if (!command) return
      await act.run("Running", async () => {
        const res = await ctx.api.resources.exec(r.id, command)
        if (res.variant !== "value") return
        const v = (fromValue(res.value) ?? {}) as Record<string, unknown>
        setOutput({ name: r.name, text: `exit ${show(v.exit)}\n${show(v.stdout)}${show(v.stderr)}` })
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
                key={(r: Resource) => r.id}
                onOpen={(r: Resource) => r.host && ctx.ui.nav.open({ kind: k.host, id: r.host, label: r.name })}
                columns={[
                  { key: "name", title: "Name", sortable: true },
                  {
                    key: "state",
                    title: "State",
                    render: (r: Resource) => <State tone={resourceTone(r.state)}>{r.state}</State>,
                  },
                  { key: "provisioner", title: "Provisioner", value: (r: Resource) => provName(r.provisioner) },
                  { key: "address", title: "Address", render: (r: Resource) => <span class="sp-mono">{r.address ?? ""}</span> },
                  { key: "host", title: "Host", value: (r: Resource) => (r.host ? "yes" : "no") },
                  {
                    key: "problem",
                    title: "",
                    render: (r: Resource) => (r.problem ? <Badge tone="danger">{r.problem.message}</Badge> : <span />),
                  },
                  { key: "createdAt", title: "Made", value: (r: Resource) => ago(r.createdAt) },
                ]}
                menu={(r: Resource) => [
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
                        await ctx.api.resources.refresh(r.id)
                        await machines.reload()
                      }),
                  },
                  { label: "Delete", danger: true, disabled: !atLeast(r.level, "manage"), run: () => void destroy(r) },
                ]}
                empty={
                  <Empty icon="nodes" title="No machines yet">
                    Make one with a provisioner: an Incus container or VM, or a Docker container on a node.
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
          types={types.value() ?? []}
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
    const types = load(() => ctx.api.provisioners.types())
    const act = useAction(ctx)
    const [adding, setAdding] = createSignal<ProvisionerType>()
    const check = (x: ProvisionerInfo) =>
      void act.run("Checking", async () => {
        const h = await ctx.api.provisioners.check(x.id)
        ctx.ui.toast({ title: `${x.name}: ${h.state}`, description: h.message, tone: healthTone(h.state) })
        await provs.reload()
      })
    const remove = async (x: ProvisionerInfo) => {
      const ok = await ctx.ui.confirm({
        title: `Remove ${x.name}?`,
        body: "Rookery forgets it. One that holds machines is kept until they are deleted.",
        confirm: "Remove",
        danger: true,
      })
      if (ok)
        await act.run("Removing", async () => {
          await ctx.api.provisioners.remove(x.id)
          await provs.reload()
        })
    }
    const rename = async (x: ProvisionerInfo) => {
      const name = await ctx.ui.prompt<string>({
        title: `Rename ${x.name}`,
        field: { key: "name", kind: "text", title: "New name", required: true },
        value: x.name,
        confirm: "Rename",
      })
      if (!name || name === x.name) return
      await act.run("Renaming", async () => {
        await ctx.api.provisioners.rename(x.id, name)
        await provs.reload()
      })
    }
    return (
      <Page label="Provisioners">
        <Section
          title="Provisioners"
          sub="Where machines are made: a node registers its own when it is applied with Incus or Docker"
        >
          <Loading data={provs} what="the provisioners">
            {(list) => (
              <Table
                rows={list}
                key={(x: ProvisionerInfo) => x.id}
                columns={[
                  { key: "name", title: "Name", sortable: true },
                  { key: "type", title: "Type" },
                  {
                    key: "health",
                    title: "Health",
                    render: (x: ProvisionerInfo) => (
                      <State tone={healthTone(x.health?.state)}>{x.health?.state ?? "not checked"}</State>
                    ),
                  },
                  { key: "resources", title: "Machines", value: (x: ProvisionerInfo) => String(x.resources) },
                  { key: "facet", title: "Facet", render: (x: ProvisionerInfo) => <span class="sp-mono">{x.facet}</span> },
                  { key: "createdAt", title: "Added", value: (x: ProvisionerInfo) => when(x.createdAt) },
                ]}
                menu={(x: ProvisionerInfo) => [
                  { label: "Check", run: () => check(x) },
                  { label: "Rename", disabled: !atLeast(x.level, "manage"), run: () => void rename(x) },
                  {
                    label: "Remove",
                    danger: true,
                    disabled: !atLeast(x.level, "manage") || x.resources > 0,
                    run: () => void remove(x),
                  },
                ]}
                empty={
                  <Empty title="No provisioners">
                    Apply a node with the docker/engine or incus/server feature, or add one from the engines below.
                  </Empty>
                }
              />
            )}
          </Loading>
        </Section>
        <Section title="Engines" sub="The implementations Rookery reaches, to register another provisioner with">
          <Loading data={types} what="the engines">
            {(list) => (
              <Table
                rows={list}
                key={(t: ProvisionerType) => t.facet}
                columns={[
                  { key: "label", title: "Engine", value: (t: ProvisionerType) => t.description.label },
                  { key: "type", title: "Type" },
                  {
                    key: "kinds",
                    title: "Makes",
                    value: (t: ProvisionerType) => t.description.kinds.map((k) => k.label).join(", "),
                  },
                  { key: "facet", title: "Facet", render: (t: ProvisionerType) => <span class="sp-mono">{t.facet}</span> },
                ]}
                menu={(t: ProvisionerType) => [{ label: "Add a provisioner", run: () => setAdding(t) }]}
                empty={<Empty title="No engines">No node offers one, and no plugin adds one.</Empty>}
              />
            )}
          </Loading>
        </Section>
        <Dialog open={!!adding()} onClose={() => setAdding(undefined)} title="Add a provisioner" description={adding()?.facet}>
          <Show when={adding()} keyed>
            {(t) => (
              <>
                <Show when={t.description.description}>
                  <p class="sp-small">{t.description.description}</p>
                </Show>
                <Form
                  fields={[
                    { key: "name", kind: "text", title: "Name", required: true },
                    ...argumentFields(t.description.settings),
                    ...t.description.secrets.map((s) => ({
                      key: `secret.${s.name}`,
                      kind: "secret",
                      title: s.label,
                      help: s.description,
                      required: s.required,
                    })),
                  ]}
                  value={argumentDefaults(t.description.settings)}
                  submit="Add"
                  onSubmit={async (v) => {
                    const secrets: Record<string, Uint8Array> = {}
                    for (const s of t.description.secrets) {
                      const x = v[`secret.${s.name}`]
                      if (x) secrets[s.name] = new TextEncoder().encode(String(x))
                    }
                    await ctx.api.provisioners.register(
                      String(v.name).trim(),
                      t.facet,
                      argumentValues(t.description.settings, v),
                      secrets,
                    )
                    setAdding(undefined)
                    ctx.ui.toast({ title: `Added ${String(v.name)}`, tone: "ok" })
                    await provs.reload()
                  }}
                />
              </>
            )}
          </Show>
        </Dialog>
      </Page>
    )
  }
}
