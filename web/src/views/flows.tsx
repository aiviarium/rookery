// What the console's flows (sparrow.flow@1, stepped with the kit's createSteps) share: following a job to its end,
// waiting for a host to come online, and the progress step that shows both.

import { Callout, State } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createSignal, onCleanup, Show } from "solid-js"
import type { HostInfo, Job, JobEvent, LogItem } from "../api"
import { jobDone, jobTone } from "../format"
import type { Ctx } from "./common"

/** How long a flow waits for a host to come online once it should. */
export const ONLINE_WAIT_MS = 120_000
/** How often it asks. */
export const ONLINE_POLL_MS = 2_000

/** A job as a flow follows it: its state and the last of its log. */
export interface Followed {
  job?: Job
  log: LogItem[]
}

/**
 * Follows a job: its state and log from Jobs.watch, then Jobs.get when the watch ends early or is not offered.
 * The result is reactive; stop ends it, and it ends by itself with the component.
 */
export function followJob(ctx: Ctx) {
  const [state, setState] = createSignal<Followed>()
  let stop = () => {}
  const start = (id: string, onEnd?: (j: Job) => void) => {
    stop()
    setState({ log: [] })
    const call = ctx.api.jobs.watch(id)
    let stopped = false
    stop = () => {
      stopped = true
      call.cancel()
    }
    const update = (f: (x: Followed) => Followed) => {
      const cur = state()
      if (!stopped && cur) setState(f(cur))
    }
    let last: Job | undefined
    const ended = (j: Job) => {
      if (!stopped && jobDone(j.state)) onEnd?.(j)
    }
    void (async () => {
      try {
        for await (const ev of call as AsyncIterable<JobEvent>) {
          if (stopped) return
          if (ev.variant === "state") {
            last = ev.value
            update((x) => ({ ...x, job: ev.value }))
            ended(ev.value)
          } else if (ev.variant === "log") update((x) => ({ ...x, log: [...x.log, ev.value].slice(-200) }))
        }
      } catch {
        // The watch ended or is not offered: the job is read below instead.
      }
      if (stopped || (last && jobDone(last.state))) return
      try {
        const j = await ctx.api.jobs.get(id)
        update((x) => ({ ...x, job: j }))
        ended(j)
      } catch {
        // What was shown stays.
      }
    })()
  }
  onCleanup(() => stop())
  return {
    state,
    start,
    stop: () => {
      stop()
      stop = () => {}
      setState(undefined)
    },
  }
}

/** Waits for a host to come online, asking every ONLINE_POLL_MS for ONLINE_WAIT_MS at most. */
export function waitOnline(ctx: Ctx) {
  const [host, setHost] = createSignal<HostInfo>()
  const [gaveUp, setGaveUp] = createSignal(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  let stopped = true
  const stop = () => {
    stopped = true
    if (timer) clearTimeout(timer)
    timer = undefined
  }
  const start = (id: string, onOnline?: (h: HostInfo) => void, waitMs = ONLINE_WAIT_MS) => {
    stop()
    stopped = false
    setGaveUp(false)
    const end = Date.now() + waitMs
    const poll = async () => {
      if (stopped) return
      try {
        const h = await ctx.api.hosts.get(id)
        if (stopped) return
        setHost(h)
        if (h.state === "online") {
          stopped = true
          onOnline?.(h)
          return
        }
      } catch {
        // Asked again below.
      }
      if (Date.now() < end) timer = setTimeout(() => void poll(), ONLINE_POLL_MS)
      else setGaveUp(true)
    }
    void poll()
  }
  onCleanup(stop)
  return {
    host,
    gaveUp,
    start,
    stop: () => {
      stop()
      setHost(undefined)
      setGaveUp(false)
    },
  }
}

/** A followed job: its state, its failure and its log. */
export function JobProgress(p: { job?: Followed; extra?: JSX.Element; waiting?: string }) {
  const failure = () => p.job?.job?.failure?.message
  // The failure is shown once: lines of the log that only repeat it are left out.
  const lines = () => (p.job?.log ?? []).map((l) => l.text).filter((t) => !failure() || !t.endsWith(failure() as string))
  return (
    <>
      <div style={{ display: "flex", gap: "8px", "align-items": "center", "flex-wrap": "wrap" }}>
        <State tone={p.job?.job ? jobTone(p.job.job.state) : "info"}>{p.job?.job?.state ?? "queued"}</State>
        {p.extra}
      </div>
      <Show when={failure()}>{(m) => <Callout tone="danger">{m()}</Callout>}</Show>
      <Show when={lines().length > 0 || !failure()}>
        <pre
          class="sp-mono sp-card"
          style={{ margin: "0", padding: "8px", "max-height": "320px", overflow: "auto", "white-space": "pre-wrap" }}
        >
          {lines().join("\n") || (p.waiting ?? "Waiting for the job…")}
        </pre>
      </Show>
    </>
  )
}

/** A choice in a flow's step: a title and a line, pressed when chosen. */
export function Choice(p: { title: JSX.Element; text?: JSX.Element; pressed?: boolean; disabled?: boolean; onPick: () => void }) {
  return (
    <button
      type="button"
      class="sp-flow__choice"
      aria-pressed={p.pressed ? "true" : "false"}
      disabled={p.disabled}
      onClick={() => p.onPick()}
    >
      <span class="sp-flow__choice-title">{p.title}</span>
      <Show when={p.text}>
        <span class="sp-flow__choice-text">{p.text}</span>
      </Show>
    </button>
  )
}
