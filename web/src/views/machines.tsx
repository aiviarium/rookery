// Machines and the provisioners that make them: rookery.machines and rookery.provisioners. A provisioner is a
// facet a nest publishes; the arguments a machine takes are its createMachine method's input, read from its
// schema. A machine made with a host joins the mesh by itself, through the engine, and is applied; no SSH.

import { Badge, Button, Callout, Control, Dialog, Empty, Field, Form, State, Table, validate } from "@aiviarium/sparrow-client/ui"
import { createSignal, onCleanup, Show } from "solid-js"
import type { HostType, JobRef, Machine, MachineState, ProvisionerInfo, ProvisionerState } from "../api"
import { ago, atLeast, validHostName } from "../format"
import { load } from "../load"
import { createForm } from "../schema"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"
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

/** The dialog that makes a machine with one provisioner, from the arguments its facet's createMachine takes. */
function MakeMachine(p: { ctx: Ctx; provisioners: ProvisionerInfo[]; open: boolean; onClose: () => void; onMade: () => void }) {
  const usable = () => p.provisioners.filter((x) => atLeast(x.level, "use"))
  const [chosen, setChosen] = createSignal<string>()
  const prov = () => usable().find((x) => x.facet === (chosen() ?? usable()[0]?.facet))
  const args = () => createForm(prov() && p.ctx.api.provisioners.schema(prov()!.facet))
  return (
    <Dialog open={p.open} onClose={p.onClose} title="Make a machine" description="A host's machine joins the mesh by itself">
      <Show
        when={usable().length}
        fallback={<Empty title="No provisioner you may use">Apply a nest with Incus or Docker.</Empty>}
      >
        {/* The provisioner applies as soon as it is picked: the arguments below are its own. */}
        <Field label="Provisioner" required for="make-machine-provisioner">
          <Control
            id="make-machine-provisioner"
            spec={{
              key: "provisioner",
              kind: "enum",
              title: "Provisioner",
              required: true,
              options: usable().map((x) => ({ value: x.facet, label: `${x.label} (${x.type})` })),
            }}
            value={prov()?.facet}
            onChange={(v) => setChosen(String(v))}
          />
        </Field>
        <Show when={prov()} keyed>
          {(pv) => (
            <Show when={args()} fallback={<Callout tone="warn">{pv.label} makes no machines.</Callout>}>
              {(as) => {
                // The kind's arguments are the provisioner's own struct, drawn by SchemaForm; name and host
                // type are Rookery's.
                let values: Record<string, unknown> = {}
                return (
                  <>
                    <SchemaForm schema={as()} onChange={(v) => (values = v)} />
                    <Form
                      fields={[
                        { key: "name", kind: "text", title: "Name", required: true, help: "The machine's, and its host's" },
                        {
                          key: "hostType",
                          kind: "enum",
                          title: "Host",
                          required: true,
                          segmented: true,
                          help: "What it becomes: a nest or a workstation is applied too; none makes the machine only",
                          options: [
                            { value: "managed", label: "Managed" },
                            { value: "nest", label: "Nest" },
                            { value: "workstation", label: "Workstation" },
                            { value: "none", label: "None" },
                          ],
                        },
                      ]}
                      value={{ hostType: "managed" }}
                      submit="Make it"
                      onSubmit={async (v) => {
                        const name = String(v.name ?? "").trim()
                        if (!validHostName(name))
                          throw new Error("A machine's name is 1 to 63 letters, digits and -, not starting with -.")
                        const bad = Object.entries(validate(as().fields, values))
                        if (bad.length) throw new Error(bad.map(([k, m]) => `${k}: ${m}`).join(" "))
                        const ht = String(v.hostType)
                        const made = await p.ctx.api.machines.create({
                          name,
                          provisioner: pv.facet,
                          arguments: values,
                          host: ht === "none" ? undefined : { name, type: ht as HostType, features: [], labels: {} },
                        })
                        started(p.ctx, `Making ${name}`, made.job)
                        p.onMade()
                        p.onClose()
                      }}
                    />
                  </>
                )
              }}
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
