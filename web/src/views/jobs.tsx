// Jobs and the audit record: what Rookery is doing and has done, and who did what.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Badge, Button, Callout, Empty, Form, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, onCleanup, Show } from "solid-js"
import type { AuditEntry, Job, JobEvent, JobState, LogItem } from "../api"
import { ago, jobDone, jobTone, principalLabel, when } from "../format"
import { load } from "../load"
import { fromValue, fromValueMap, show } from "../value"
import { type Ctx, kinds, Loading, Missing, Page, Section, useAction } from "./common"

export function jobsPlace(ctx: Ctx) {
  const k = kinds(ctx.ns)
  return function Jobs() {
    if (!ctx.api.has("rookery.jobs")) return <Missing facet="rookery.jobs" what="Jobs" />
    const [states, setStates] = createSignal<JobState[]>([])
    const jobs = load(() => ctx.api.jobs.list({ states: states(), limit: 200 }))
    const timer = setInterval(() => void jobs.reload(), 5000)
    onCleanup(() => clearInterval(timer))
    const filters: { label: string; states: JobState[] }[] = [
      { label: "All", states: [] },
      { label: "Running", states: ["queued", "running"] },
      { label: "Failed", states: ["failed"] },
    ]
    return (
      <Page label="Jobs">
        <Section
          title="Jobs"
          sub="Work Rookery runs: applies, removals, plugin installs and the rest"
          end={filters.map((f) => (
            <Button
              size="sm"
              variant={states().join() === f.states.join() ? "primary" : "default"}
              onClick={() => {
                setStates(f.states)
                queueMicrotask(() => void jobs.reload())
              }}
            >
              {f.label}
            </Button>
          ))}
        >
          <Loading data={jobs} what="the jobs">
            {(list) => (
              <Table
                rows={list}
                key={(j: Job) => j.id}
                onOpen={(j: Job) => ctx.ui.nav.open({ kind: k.job, id: j.id, label: j.kind })}
                columns={[
                  { key: "kind", title: "Job", sortable: true },
                  { key: "subject", title: "On", value: (j: Job) => j.subject ?? "" },
                  { key: "state", title: "State", render: (j: Job) => <Badge tone={jobTone(j.state)}>{j.state}</Badge> },
                  { key: "createdBy", title: "By", value: (j: Job) => principalLabel(j.createdBy) },
                  { key: "createdAt", title: "Made", value: (j: Job) => ago(j.createdAt) },
                ]}
                empty={<Empty icon="refresh" title="No jobs" />}
              />
            )}
          </Loading>
        </Section>
      </Page>
    )
  }
}

/** A job, followed with rookery.jobs Jobs.watch while it runs. */
export function jobView(ctx: Ctx) {
  return function JobView(p: { target: Ref }) {
    const id = p.target.id
    const job = load(() => ctx.api.jobs.get(id))
    const [log, setLog] = createSignal<LogItem[]>([])
    const act = useAction(ctx)
    let stopped = false
    const call = ctx.api.jobs.watch(id)
    onCleanup(() => {
      stopped = true
      call.cancel()
    })
    void (async () => {
      try {
        for await (const ev of call as AsyncIterable<JobEvent>) {
          if (stopped) return
          if (ev.variant === "state") job.set(ev.value)
          else if (ev.variant === "log") setLog((l) => [...l, ev.value])
        }
      } catch {
        // The watch ended or is not offered: what was loaded stays.
      }
    })()
    return (
      <Page label="Job">
        <Loading data={job} what="the job">
          {(j) => (
            <Section
              title={j.kind}
              sub={<Badge tone={jobTone(j.state)}>{j.state}</Badge>}
              end={
                <>
                  <Show when={!jobDone(j.state)}>
                    <Button
                      size="sm"
                      variant="danger"
                      busy={act.busy()}
                      onClick={() => void act.run("Cancelling", async () => job.set(await ctx.api.jobs.cancel(id)))}
                    >
                      Cancel
                    </Button>
                  </Show>
                  <Show when={j.state === "failed" || j.state === "cancelled"}>
                    <Button
                      size="sm"
                      busy={act.busy()}
                      onClick={() =>
                        void act.run("Retrying", async () => {
                          const r = await ctx.api.jobs.retry(id)
                          ctx.ui.nav.open({ kind: p.target.kind, id: r.id, label: r.kind }, { as: "replace" })
                        })
                      }
                    >
                      Retry
                    </Button>
                  </Show>
                </>
              }
            >
              <Show when={j.failure}>
                {(f) => (
                  <Callout tone="danger" title="It failed">
                    {f().message}
                  </Callout>
                )}
              </Show>
              <Props
                items={[
                  { label: "Id", value: j.id, mono: true },
                  { label: "On", value: j.subject ?? "nothing in particular", mono: !!j.subject },
                  { label: "By", value: principalLabel(j.createdBy) },
                  { label: "Made", value: when(j.createdAt) },
                  { label: "Started", value: when(j.startedAt) || "not yet" },
                  { label: "Ended", value: when(j.finishedAt) || "not yet" },
                  { label: "Attempt", value: `${j.attempt} of ${j.maxAttempts}` },
                  ...(j.progress
                    ? [
                        {
                          label: "Progress",
                          value: `${j.progress.done}${j.progress.total ? ` of ${j.progress.total}` : ""} ${j.progress.note ?? ""}`,
                        },
                      ]
                    : []),
                  ...Object.entries(fromValueMap(j.params)).map(([k, v]) => ({ label: k, value: show(v), mono: true })),
                  ...(j.result ? [{ label: "Result", value: show(fromValue(j.result)), mono: true }] : []),
                ]}
              />
            </Section>
          )}
        </Loading>
        <Section title="Log">
          <Show when={log().length} fallback={<div class="sp-muted">Nothing logged yet.</div>}>
            <pre
              class="sp-mono sp-card"
              style={{ padding: "8px", "max-height": "60vh", overflow: "auto" }}
              role="log"
              aria-label="Job log"
            >
              {log()
                .map((l) => `${when(l.at)} ${l.level}: ${l.text}`)
                .join("\n")}
            </pre>
          </Show>
        </Section>
      </Page>
    )
  }
}

export function auditPlace(ctx: Ctx) {
  return function Audit() {
    if (!ctx.api.has("rookery.audit")) return <Missing facet="rookery.audit" what="The audit record" />
    const [q, setQ] = createSignal<{ actor?: string; action?: string; failedOnly?: boolean }>({})
    const entries = load(() =>
      ctx.api.audit.list({
        actor: q().actor,
        actions: q().action ? [q().action!] : [],
        failedOnly: q().failedOnly,
        limit: 200,
      }),
    )
    return (
      <Page label="Audit">
        <Section title="Audit" sub="Who did what, newest first. Administrators only.">
          <Form
            fields={[
              { key: "actor", kind: "text", title: "Who", placeholder: "user:ada", mono: true },
              { key: "action", kind: "text", title: "What", placeholder: "rookery.hosts.* ", mono: true },
              { key: "failedOnly", kind: "boolean", title: "Only what failed" },
            ]}
            submit="Show"
            onSubmit={async (v) => {
              setQ({
                actor: String(v.actor ?? "").trim() || undefined,
                action: String(v.action ?? "").trim() || undefined,
                failedOnly: !!v.failedOnly,
              })
              await new Promise((r) => queueMicrotask(() => r(null)))
              await entries.reload()
            }}
          />
          <Loading data={entries} what="the audit record">
            {(list) => (
              <Table
                rows={list}
                key={(e: AuditEntry) => String(e.seq)}
                columns={[
                  { key: "at", title: "When", value: (e: AuditEntry) => when(e.at) },
                  { key: "actor", title: "Who", value: (e: AuditEntry) => principalLabel(e.actor) },
                  { key: "action", title: "What", sortable: true },
                  { key: "subject", title: "On", value: (e: AuditEntry) => e.subject ?? "" },
                  {
                    key: "outcome",
                    title: "",
                    render: (e: AuditEntry) =>
                      e.outcome ? <Badge tone="danger">{e.outcome.message}</Badge> : <Badge tone="ok">done</Badge>,
                  },
                ]}
                empty={<Empty title="Nothing recorded" />}
              />
            )}
          </Loading>
        </Section>
      </Page>
    )
  }
}
