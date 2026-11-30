// A roll-out, as a flow (sparrow.flow@1): which hosts (by type, or chosen), how many at a time, a review of the
// hosts it applies, then the job (Actions.rollout, what rookery rollout runs).

import { Button, Callout, Control, createSteps, Field, Flow, Props } from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, Match, Show, Switch } from "solid-js"
import type { HostInfo, HostType, JobRef } from "../api"
import { jobDone } from "../format"
import { describe } from "../rpc"
import { type Ctx, kinds } from "./common"
import { followJob, JobProgress } from "./flows"

type Step = "which" | "review" | "progress"

const APPLIED: HostType[] = ["nest", "workstation"]

export function RolloutFlow(p: { ctx: Ctx; open: boolean; hosts: HostInfo[]; onClose: () => void }) {
  const k = kinds(p.ctx.ns)
  const [types, setTypes] = createSignal<HostType[]>([...APPLIED])
  const [only, setOnly] = createSignal<string[]>([])
  const [batch, setBatch] = createSignal(1)
  const [stop, setStop] = createSignal(true)
  const [ref, setRef] = createSignal<JobRef>()
  const job = followJob(p.ctx)
  const s = createSteps<Step>({
    steps: () => ["which", "review", "progress"],
    label: (x) => ({ which: "Hosts", review: "Review", progress: "Applying" })[x],
    final: ["progress"],
    describe,
  })
  const applicable = createMemo(() => p.hosts.filter((h) => APPLIED.includes(h.type) && h.level === "manage"))
  const chosen = createMemo(() =>
    only().length ? applicable().filter((h) => only().includes(h.id)) : applicable().filter((h) => types().includes(h.type)),
  )
  const reset = () => {
    job.stop()
    setTypes([...APPLIED])
    setOnly([])
    setBatch(1)
    setStop(true)
    setRef(undefined)
    s.reset()
  }
  const close = () => {
    const j = ref()
    const st = job.state()?.job?.state
    if (j && !(st && jobDone(st)))
      p.ctx.ui.toast({
        title: "Rolling out",
        description: "It goes on as a job.",
        tone: "info",
        action: { label: "Follow", run: () => p.ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind }) },
      })
    reset()
    p.onClose()
  }
  const start = () =>
    s.run(async () => {
      const j = await p.ctx.api.hosts.rollout({
        hosts: only().length ? only() : [],
        types: only().length ? [] : types(),
        batch: batch(),
        stopOnFailure: stop(),
      })
      setRef(j)
      s.go("progress")
      job.start(j.id)
    })
  const heading = () => {
    if (s.is("which")) return "Which hosts?"
    if (s.is("review")) return `Apply ${chosen().length === 1 ? "1 host" : `${chosen().length} hosts`}?`
    const st = job.state()?.job?.state
    if (!st || !jobDone(st)) return "Rolling out"
    return st === "succeeded" ? "Rolled out" : "The roll-out did not finish"
  }
  const toggle = <T,>(l: T[], x: T, on: boolean) => (on ? [...l.filter((y) => y !== x), x] : l.filter((y) => y !== x))
  return (
    <Flow
      open={p.open}
      onClose={close}
      title="Roll out"
      steps={s.flowSteps()}
      step={s.step()}
      heading={heading()}
      description={
        s.is("which")
          ? "Each host's current profile is built and applied, a batch at a time, as one job."
          : s.is("review")
            ? "Hosts that are offline when their turn comes fail their apply."
            : "It runs as a job; you can close this and follow it from Jobs."
      }
      onBack={s.onBack()}
      closeLabel={s.closeLabel()}
      footer={
        <Switch>
          <Match when={s.is("which")}>
            <Button
              variant="primary"
              onClick={() =>
                void s.next(() => {
                  if (!chosen().length) throw new Error("No host to apply: choose a type or hosts.")
                })
              }
            >
              Next
            </Button>
          </Match>
          <Match when={s.is("review")}>
            <Button variant="primary" busy={s.busy()} onClick={() => void start()}>
              Roll out
            </Button>
          </Match>
          <Match when={s.is("progress") && ref()}>
            <Button
              onClick={() => {
                const j = ref()!
                close()
                p.ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind })
              }}
            >
              Open the job
            </Button>
          </Match>
        </Switch>
      }
    >
      <Show when={s.error()}>{(e) => <Callout tone="danger">{e()}</Callout>}</Show>
      <Switch>
        <Match when={s.is("which")}>
          <div class="sp-section__title">By type</div>
          <For each={APPLIED}>
            {(t) => (
              <Field label={`Every ${t}`} for={`rollout-type-${t}`} inline>
                <Control
                  id={`rollout-type-${t}`}
                  spec={{ key: t, kind: "boolean", title: t, readOnly: only().length > 0 }}
                  value={types().includes(t)}
                  onChange={(v) => setTypes((l) => toggle(l, t, v === true))}
                />
              </Field>
            )}
          </For>
          <Show when={applicable().length}>
            <div class="sp-section__title">Or only these</div>
            <For each={applicable()}>
              {(h) => (
                <Field label={h.name} help={`${h.type}, ${h.state}`} for={`rollout-host-${h.id}`} inline>
                  <Control
                    id={`rollout-host-${h.id}`}
                    spec={{ key: h.id, kind: "boolean", title: h.name }}
                    value={only().includes(h.id)}
                    onChange={(v) => setOnly((l) => toggle(l, h.id, v === true))}
                  />
                </Field>
              )}
            </For>
          </Show>
          <Field label="At a time" for="rollout-batch" help="1 to 4 hosts">
            <Control
              id="rollout-batch"
              spec={{ key: "batch", kind: "number", title: "At a time", min: 1, max: 4, step: 1 }}
              value={batch()}
              onChange={(v) => setBatch(Math.min(4, Math.max(1, Math.round(Number(v) || 1))))}
            />
          </Field>
          <Field label="Stop at the first failure" for="rollout-stop" inline>
            <Control
              id="rollout-stop"
              spec={{ key: "stop", kind: "boolean", title: "Stop at the first failure" }}
              value={stop()}
              onChange={(v) => setStop(v === true)}
            />
          </Field>
        </Match>
        <Match when={s.is("review")}>
          <Props
            items={[
              {
                label: "Hosts",
                value: chosen()
                  .map((h) => h.name)
                  .join(", "),
              },
              { label: "At a time", value: String(batch()) },
              { label: "On a failure", value: stop() ? "stop" : "go on with the others" },
            ]}
          />
          <Show when={chosen().some((h) => h.state !== "online")}>
            <Callout tone="warn">
              Offline now:{" "}
              {chosen()
                .filter((h) => h.state !== "online")
                .map((h) => h.name)
                .join(", ")}
              .
            </Callout>
          </Show>
        </Match>
        <Match when={s.is("progress")}>
          <JobProgress job={job.state()} />
        </Match>
      </Switch>
    </Flow>
  )
}
