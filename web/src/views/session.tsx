// A host's sessions: its terminals, listed live, a terminal joined through Sessions.attach and drawn with
// sparrow.terminal@1, coding agents started with a task, and a process's output.

import type { ActionItem, Ref, TerminalStream, Tone } from "@aiviarium/sparrow-client/ui"
import {
  Actions,
  Badge,
  Callout,
  Dialog,
  Empty,
  Form,
  Terminal as KitTerminal,
  LogViewer,
  State,
  Table,
} from "@aiviarium/sparrow-client/ui"
import { createMemo, createSignal, For, onCleanup, Show, untrack } from "solid-js"
import type { Session, SessionEvent, TerminalsStatus, TerminalTemplate } from "../api"
import { ago } from "../format"
import type { host } from "../generated"
import { load } from "../load"
import { type Call, Code, describe } from "../rpc"
import { sessionStream } from "../terminal"
import { type Ctx, Page, Section, useAction } from "./common"

type Attached = host.Attached
type Host = ReturnType<Ctx["api"]["host"]>

/** How long a lost watch or attach waits before it starts again. */
export const SESSIONS_RETRY_MS = 2_000

export const sessionTitle = (s: Session) => s.title || s.command.join(" ") || s.kind

/** A session's state in a word: what its agent says, else whether it runs. */
export function sessionState(s: Session): { tone: Tone; word: string } {
  if (s.state === "exited") return { tone: "neutral", word: s.exitCode ? `exited ${s.exitCode}` : "exited" }
  const a = s.agent?.state
  if (!a) return { tone: "ok", word: "running" }
  const tone: Record<string, Tone> = { working: "info", blocked: "warn", error: "danger", idle: "ok", done: "ok" }
  return { tone: tone[a] ?? "neutral", word: a }
}

/** The labels a person set, as key=value. */
const labelsOf = (s: Session) => Object.entries(s.labels ?? {}).map(([k, v]) => (v ? `${k}=${v}` : k))

/** A host's sessions, live: Sessions.watch's snapshot and changes, started again when it ends. */
export function watchSessions(h: Host) {
  const [list, setList] = createSignal<Session[]>()
  const [error, setError] = createSignal<string>()
  let call: Call | undefined
  let stopped = false
  let retry: ReturnType<typeof setTimeout> | undefined
  const byId = new Map<string, Session>()
  const show = () => setList([...byId.values()].sort((a, b) => +new Date(b.startedAt) - +new Date(a.startedAt)))
  const poll = async () => {
    // A rookeryd without Sessions.watch is listed now and then instead.
    try {
      byId.clear()
      for (const s of await h.sessions(false)) byId.set(s.id, s)
      show()
      setError(undefined)
    } catch (e) {
      setError(describe(e))
    }
    if (!stopped) retry = setTimeout(() => void poll(), 5_000)
  }
  const watch = async () => {
    if (stopped) return
    const c = h.watch()
    call = c
    try {
      for await (const ev of c as AsyncIterable<SessionEvent>) {
        if (ev.kind === "snapshot") byId.clear()
        for (const s of ev.sessions) byId.set(s.id, s)
        if (ev.removed) byId.delete(ev.removed)
        setError(undefined)
        show()
      }
    } catch (e) {
      const code = (e as { code?: number }).code
      if (code === Code.unimplemented) return void poll()
      if (!stopped && call === c) setError(describe(e))
    }
    if (!stopped && call === c) retry = setTimeout(() => void watch(), SESSIONS_RETRY_MS)
  }
  void watch()
  onCleanup(() => {
    stopped = true
    if (retry) clearTimeout(retry)
    call?.cancel()
  })
  return { list, error, reload: () => call?.cancel() }
}

/** Picks a file and resolves with it, or undefined. */
function pickFile(): Promise<File | undefined> {
  return new Promise((ok) => {
    const i = document.createElement("input")
    i.type = "file"
    i.onchange = () => ok(i.files?.[0])
    i.click()
  })
}

/** What can be done to a session, for a row's menu and the session's head. Destructive ones come last. */
export function sessionActions(
  ctx: Ctx,
  h: Host,
  s: Session,
  act: ReturnType<typeof useAction>,
  o: { open?: () => void; openBeside?: () => void; closed?: () => void; head?: boolean } = {},
): ActionItem[] {
  const live = s.state === "running"
  const lasting = !!s.lasting
  const items: ActionItem[] = []
  if (o.open) items.push({ label: "Open", icon: "terminal", run: o.open })
  if (o.openBeside) items.push({ label: "Open beside", icon: "panel-right", run: o.openBeside })
  if (lasting && live) {
    items.push({
      label: "Send",
      icon: "send",
      primary: o.head,
      run: async () => {
        const text = await ctx.ui.prompt({
          title: "Send",
          field: { key: "text", kind: "longtext", required: true },
          confirm: "Send",
        })
        if (typeof text === "string" && text.trim()) await act.run("Sending", () => h.terminals.send(s.id, text))
      },
    })
    if (s.agent)
      items.push({
        label: "Interrupt",
        icon: "square",
        primary: o.head,
        run: () =>
          void act.run("Interrupting", async () => {
            const r = await h.terminals.interrupt(s.id)
            ctx.ui.toast({ title: r.outcome.replace("_", " "), tone: r.outcome === "stopped" ? "ok" : "info" })
          }),
      })
    items.push({
      label: "Ctrl+C",
      icon: "keyboard",
      run: () => void act.run("Pressing", () => h.terminals.keys(s.id, ["ctrl+c"])),
    })
    items.push({
      label: "Put a file",
      icon: "upload",
      run: async () => {
        const f = await pickFile()
        if (!f) return
        await act.run("Uploading", async () => {
          const r = await h.terminals.put(s.id, f.name, new Uint8Array(await f.arrayBuffer()))
          await navigator.clipboard?.writeText(r.path).catch(() => {})
          ctx.ui.toast({ title: r.path, tone: "ok" })
        })
      },
    })
  }
  if (lasting) {
    items.push({
      label: "Label",
      icon: "tag",
      run: async () => {
        const v = await ctx.ui.prompt({
          title: "Label",
          field: { key: "label", kind: "text", required: true, placeholder: "key=value" },
          confirm: "Set",
        })
        if (typeof v !== "string" || !v.trim()) return
        const [k, ...rest] = v.trim().split("=")
        await act.run("Labelling", () => h.terminals.label(s.id, { [k!.trim()]: rest.join("=").trim() || "" }))
      },
    })
    for (const l of labelsOf(s))
      items.push({
        label: `Remove ${l}`,
        icon: "x",
        group: "labels",
        run: () => void act.run("Labelling", () => h.terminals.label(s.id, { [l.split("=")[0]!]: "" })),
      })
    if (live)
      items.push({
        label: s.keep ? "Stop keeping a shell" : "Keep a shell",
        icon: "pin",
        run: () => void act.run("Saving", () => h.terminals.keep(s.id, !s.keep)),
      })
  }
  if (lasting && live)
    items.push({
      label: "Kill",
      icon: "zap",
      danger: true,
      run: async () => {
        const ok = await ctx.ui.confirm({
          title: `Kill ${sessionTitle(s)}?`,
          body: "Its program ends.",
          confirm: "Kill",
          danger: true,
        })
        if (ok) await act.run("Killing", () => h.terminals.kill(s.id))
      },
    })
  items.push({
    label: lasting && !live ? "Remove" : "Close",
    icon: "trash",
    danger: true,
    run: async () => {
      const ok = await ctx.ui.confirm({
        title: `${lasting && !live ? "Remove" : "Close"} ${sessionTitle(s)}?`,
        body: live ? "Its program ends." : "Its screen and history are gone.",
        confirm: lasting && !live ? "Remove" : "Close",
        danger: true,
      })
      if (ok)
        await act.run("Closing", async () => {
          await h.close(s.id)
          o.closed?.()
        })
    },
  })
  return items
}

/** The agents a terminal can be started as: the host's templates, Claude Code and Codex. */
function agentOptions(templates: TerminalTemplate[]) {
  return [
    { value: "cmd:claude", label: "Claude Code" },
    { value: "cmd:codex --no-daemon", label: "Codex" },
    ...templates.filter((t) => !t.error).map((t) => ({ value: `tpl:${t.name}`, label: t.name })),
  ]
}

/** Starts a coding agent with its task in a lasting terminal. */
export function StartAgent(p: { ctx: Ctx; host: string; open: boolean; onClose: () => void; started: (s: Session) => void }) {
  const h = p.ctx.api.host(p.host)
  const templates = load(() => h.terminals.templates().catch(() => [] as TerminalTemplate[]))
  return (
    <Dialog open={p.open} onClose={p.onClose} title="Start an agent">
      <Show when={p.open}>
        <Form
          fields={[
            { key: "agent", kind: "enum", title: "Agent", required: true, options: agentOptions(templates.value() ?? []) },
            { key: "task", kind: "longtext", title: "Task" },
            { key: "cwd", kind: "text", title: "Folder", placeholder: "~" },
          ]}
          value={{ agent: "cmd:claude" }}
          submit="Start"
          onSubmit={async (v) => {
            const agent = String(v.agent)
            const task = String(v.task ?? "").trim()
            const cwd = String(v.cwd ?? "").trim()
            const s = agent.startsWith("tpl:")
              ? await h.terminals.run({ template: agent.slice(4), task, cwd, size: { cols: 120, rows: 32 } })
              : await h.terminals.run({ command: agent.slice(4).split(" "), task, cwd, size: { cols: 120, rows: 32 } })
            p.onClose()
            p.started(s)
          }}
        />
      </Show>
    </Dialog>
  )
}

/** A host's terminals and processes, live, with what can be done to each. */
export function HostTerminals(p: { ctx: Ctx; host: string; manage: boolean; open: (s: Session, as?: "push" | "side") => void }) {
  const ctx = p.ctx
  const h = ctx.api.host(p.host)
  const sessions = watchSessions(h)
  const status = load<TerminalsStatus | undefined>(() => h.terminals.status().catch(() => undefined))
  const act = useAction(ctx)
  const [starting, setStarting] = createSignal(false)
  const lasting = () => status.value()?.available === true
  const open = (root: boolean) =>
    act.run("Opening a terminal", async () => {
      const size = { cols: 120, rows: 32 }
      const s = root ? await h.openAs({ account: "root", size, title: "root" }) : await h.open({ kind: "terminal", size })
      p.open(s)
    })
  const head = (): ActionItem[] => [
    { label: "New terminal", icon: "plus", primary: true, busy: act.busy(), run: () => void open(false) },
    ...(lasting() ? [{ label: "Start an agent", icon: "bot", primary: true, run: () => setStarting(true) }] : []),
    ...(p.manage ? [{ label: "Root terminal", icon: "shield", run: () => void open(true) }] : []),
  ]
  return (
    <Section title="Terminals" end={<Actions label="Terminal actions" items={head()} />}>
      <Show when={status.value()?.problem}>{(m) => <Callout tone="warn" title={m()} />}</Show>
      <Show when={(status.value()?.missing.length ?? 0) > 0}>
        <Callout
          tone="warn"
          title={`Terminal core ${status.value()?.version ?? ""} lacks ${status.value()?.missing.join(", ")}`}
        />
      </Show>
      <Show when={sessions.error()}>{(e) => <Callout tone="warn" title={e()} />}</Show>
      <Table
        rows={sessions.list() ?? []}
        loading={!sessions.list() && !sessions.error()}
        key={(s: Session) => s.id}
        persist="rookery.console.host.terminals"
        onOpen={(s: Session) => p.open(s)}
        columns={[
          {
            key: "title",
            title: "Terminal",
            value: sessionTitle,
            render: (s: Session) => (
              <span class="rk-row rk-row--tight">
                <span>{sessionTitle(s)}</span>
                <Show when={s.account === "root"}>
                  <Badge tone="warn">root</Badge>
                </Show>
                <For each={labelsOf(s)}>{(l) => <Badge>{l}</Badge>}</For>
              </span>
            ),
          },
          {
            key: "state",
            title: "State",
            sortValue: (s: Session) => sessionState(s).word,
            render: (s: Session) => <State tone={sessionState(s).tone}>{sessionState(s).word}</State>,
          },
          {
            key: "startedAt",
            title: "Started",
            value: (s: Session) => ago(s.startedAt),
            sortValue: (s: Session) => +new Date(s.startedAt),
          },
        ]}
        menu={(s: Session) => sessionActions(ctx, h, s, act, { open: () => p.open(s), openBeside: () => p.open(s, "side") })}
        empty={<Empty title="No terminals" />}
      />
      <StartAgent ctx={ctx} host={p.host} open={starting()} onClose={() => setStarting(false)} started={(s) => p.open(s)} />
    </Section>
  )
}

/**
 * A terminal joined: its attach as sparrow.terminal@1's stream, with size, focus and the emulator's replies as the
 * attach's control frames (a terminal that ends with rookeryd also gets its size by Sessions.resize, which an older
 * rookeryd needs). When the stream ends while the program runs (a kept terminal's program was replaced), it joins
 * again.
 */
export function Terminal(p: { ctx: Ctx; host: string; session: string; lasting?: boolean; readOnly?: boolean }) {
  const h = p.ctx.api.host(p.host)
  const [joined, setJoined] = createSignal<{ stream: TerminalStream; call: Call; n: number }>()
  let stopped = false
  let n = 0
  const join = () => {
    if (stopped) return
    const call = h.join(p.session, { readOnly: p.readOnly })
    const stream = sessionStream(call, {
      observe: p.readOnly,
      resize: p.lasting ? undefined : (cols, rows) => void h.resize(p.session, { cols, rows }).catch(() => {}),
    })
    stream.onClose?.(async () => {
      if (stopped) return
      const s = await h.session(p.session).catch(() => undefined)
      if (s?.state === "running" && !stopped) setTimeout(join, SESSIONS_RETRY_MS)
    })
    setJoined({ stream, call, n: ++n })
  }
  join()
  onCleanup(() => {
    stopped = true
    joined()?.call.cancel()
  })
  return (
    <div class="rk-term-pane" data-terminal={p.session}>
      <Show when={joined()} keyed>
        {(j) => <KitTerminal label="Terminal" stream={j.stream} autoFocus />}
      </Show>
    </div>
  )
}

/** How long following a process's output waits before it attaches again after a failure. */
export const OUTPUT_RETRY_MS = 1_000

/**
 * A process's output, streamed: Sessions.attach from the start, read-only, its bytes as they come. When the stream
 * ends while the program still runs (the viewer fell too far behind), it attaches again from where it got to;
 * once the program has ended, the rest of the transcript is read once.
 */
export function ProcessOutput(p: { ctx: Ctx; host: string; session: Session }) {
  const h = p.ctx.api.host(p.host)
  const [text, setText] = createSignal("")
  const [error, setError] = createSignal<string>()
  const dec = new TextDecoder()
  let at = 0
  let call: Call | undefined
  let stopped = false
  const add = (b: Uint8Array, last = false) => {
    const t = dec.decode(b, { stream: !last })
    if (t) setText((x) => x + t)
  }
  const follow = async () => {
    for (let fails = 0; !stopped && fails < 10; ) {
      const c = h.attach(p.session.id, at)
      call = c
      try {
        const res = (await c.result()) as Attached
        at = res.offset
        for await (const chunk of c.byteChunks(res.output)) {
          if (stopped) return
          at += chunk.length
          add(chunk)
        }
        if (stopped) return
        setError(undefined)
        const s = await h.session(p.session.id)
        if (s.state !== "running") {
          const rest = await h.output(p.session.id, at)
          add(rest.data, true)
          return
        }
      } catch (e) {
        if (stopped) return
        fails++
        setError(describe(e))
        await new Promise((ok) => setTimeout(ok, OUTPUT_RETRY_MS))
      }
    }
  }
  void follow()
  onCleanup(() => {
    stopped = true
    call?.cancel()
  })
  return (
    <>
      <Show when={error()}>{(e) => <Callout tone="warn">{e()}</Callout>}</Show>
      <LogViewer
        label="Output"
        entries={(text().replace(/\n$/, "") || undefined)?.split("\n").map((t, id) => ({ id, text: t })) ?? []}
        height="70vh"
      />
    </>
  )
}

export function sessionView(ctx: Ctx) {
  return function SessionView(p: { target: Ref }) {
    const host = p.target.params?.host ?? ""
    const id = p.target.id
    const h = ctx.api.host(host)
    const act = useAction(ctx)
    // The session as the watch has it, so its state and labels stay current.
    const sessions = watchSessions(h)
    const first = load(() => h.session(id))
    const info = () => sessions.list()?.find((s) => s.id === id) ?? first.value()
    const shape = createMemo(() => {
      const s = info()
      return s && (s.kind === "process" ? "process" : s.lasting ? "lasting" : "terminal")
    })
    return (
      <Page label="Session">
        <div class="rk-term-view">
          <Section
            title={(info() && sessionTitle(info()!)) || p.target.label || "Session"}
            sub={<Show when={info()}>{(s) => <State tone={sessionState(s()).tone}>{sessionState(s()).word}</State>}</Show>}
            end={
              <Show when={info()}>
                {(s) => (
                  <Actions
                    label="Session actions"
                    items={sessionActions(ctx, h, s(), act, { head: true, closed: () => ctx.ui.nav.up() })}
                  />
                )}
              </Show>
            }
          >
            <Show when={first.error()}>{(e) => <Callout tone="warn" title={describe(e())} />}</Show>
            {/* Drawn again only when what draws it changes, not on every change the watch brings. */}
            <Show when={shape()} keyed>
              {(k) =>
                k === "process" ? (
                  <ProcessOutput ctx={ctx} host={host} session={untrack(info)!} />
                ) : (
                  <Terminal ctx={ctx} host={host} session={id} lasting={k === "lasting"} />
                )
              }
            </Show>
          </Section>
        </div>
      </Page>
    )
  }
}
