// A session on a host: a terminal drawn from the host's screen, or a process's output.

import type { Ref, TerminalStream } from "@aiviarium/sparrow-client/ui"
import { Actions, Button, Callout, Terminal as KitTerminal, LogViewer, State, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, onCleanup, onSettled, Show } from "solid-js"
import type { Screen, Session } from "../api"
import type { host } from "../generated"
import { load } from "../load"
import { type Call, describe } from "../rpc"
import { fitSize, HcConnection, type HcTerminal, keyBytes, TerminalModel } from "../terminal"
import { type Ctx, Page, Section, useAction } from "./common"

const enc = new TextEncoder()
type Attached = host.Attached

/** The terminal: a focusable grid of the host's screen; keys go to the session. */
export function Terminal(p: { ctx: Ctx; host: string; session: string }) {
  const h = p.ctx.api.host(p.host)
  const [screen, setScreen] = createSignal<Screen>()
  const [ended, setEnded] = createSignal(false)
  const [error, setError] = createSignal<string>()
  const model = new TerminalModel(
    p.session,
    {
      screen: (s) => h.screen(s),
      write: (s, d) => h.write(s, d),
      resize: (s, size) => h.resize(s, size),
      get: async (s) => (await h.sessions(false).catch(() => [] as Session[])).find((x) => x.id === s),
    },
    () => {
      setScreen(model.screen)
      setEnded(model.ended)
      setError(model.error)
    },
  )
  model.start()
  onCleanup(() => model.stop())
  let box: HTMLDivElement | undefined
  const fit = () => {
    if (!box) return
    const r = box.getBoundingClientRect()
    if (r.width < 50 || r.height < 50) return
    void model.resize(fitSize(r.width - 16, r.height - 16, 8.4, 17))
  }
  onSettled(() => {
    fit()
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => fit()) : undefined
    if (ro && box) ro.observe(box)
    return () => ro?.disconnect()
  })
  const onKey = (ev: KeyboardEvent) => {
    const b = keyBytes(ev)
    if (!b) return
    ev.preventDefault()
    model.type(b)
  }
  const onPaste = (ev: ClipboardEvent) => {
    const text = ev.clipboardData?.getData("text")
    if (!text) return
    ev.preventDefault()
    model.type(enc.encode(text))
  }
  const line = (s: Screen, i: number, text: string) => {
    if (i !== s.cursorRow || ended()) return text
    const col = Math.min(s.cursorCol, text.length)
    const pad = text.padEnd(col + 1, " ")
    return (
      <>
        {pad.slice(0, col)}
        <span class="rk-term__cursor">{pad[col]}</span>
        {pad.slice(col + 1)}
      </>
    )
  }
  return (
    <div class="rk-stack rk-full">
      <Show when={error() && !ended()}>
        <Callout tone="warn">{error()}</Callout>
      </Show>
      <Show when={ended()}>
        <Callout tone="info" title="The session ended" />
      </Show>
      {/* biome-ignore lint/a11y/useSemanticElements: a terminal draws its screen itself, so it is no input */}
      {/* biome-ignore lint/a11y/useFocusableInteractive: it has tabindex; biome reads Solid's lowercase name as none */}
      <div
        ref={(el: HTMLDivElement) => {
          box = el
        }}
        tabindex={0}
        role="textbox"
        aria-label="Terminal"
        aria-multiline="true"
        data-terminal={p.session}
        class="sp-mono rk-term"
        onKeyDown={onKey}
        onPaste={onPaste}
      >
        <Show when={screen()} fallback={<span class="sp-muted">Connecting…</span>}>
          {(s) => <For each={s().lines}>{(text, i) => <div>{line(s(), i(), text) || " "}</div>}</For>}
        </Show>
      </div>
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
    const info = load(async () => (await h.sessions(true).catch(() => h.sessions(false))).find((s) => s.id === id))
    const act = useAction(ctx)
    const close = async () => {
      const ok = await ctx.ui.confirm({
        title: "Close this session?",
        body: "Its program is ended.",
        confirm: "Close",
        danger: true,
      })
      if (ok)
        await act.run("Closing", async () => {
          await h.close(id)
          ctx.ui.nav.up()
        })
    }
    return (
      <Page label="Session">
        <Section
          title={p.target.label ?? "Session"}
          sub={
            <Show when={info.value()}>
              {(s) => (
                <State tone={s().state === "running" ? "ok" : "neutral"}>{`${s().kind} as ${s().account}, ${s().state}`}</State>
              )}
            </Show>
          }
          end={
            <Actions
              label="Session actions"
              items={[{ label: "Close session", icon: "x", danger: true, busy: act.busy(), run: () => void close() }]}
            />
          }
        >
          <Show when={info.value()?.kind === "process"} fallback={<Terminal ctx={ctx} host={host} session={id} />}>
            <ProcessOutput ctx={ctx} host={host} session={info.value()!} />
          </Show>
        </Section>
      </Page>
    )
  }
}

/** Terminals herdr core keeps on the host, through Terminals.connect, drawn with sparrow.terminal@1. */
export function HerdrTerminals(p: { ctx: Ctx; host: string }) {
  const h = p.ctx.api.host(p.host)
  const conn = new HcConnection(h.terminalsConnect())
  onCleanup(() => conn.dispose())
  const [list, setList] = createSignal<HcTerminal[]>([])
  const [error, setError] = createSignal<string>()
  const [open, setOpen] = createSignal<string>()
  const refresh = async () => {
    try {
      await conn.ready()
      const r = await conn.rpc<{ terminals: HcTerminal[] }>("terminal.list", {})
      setList(r.terminals ?? [])
      setError(undefined)
    } catch (e) {
      setError(describe(e))
    }
  }
  void refresh()
  const create = async () => {
    try {
      await conn.ready()
      const r = await conn.rpc<{ terminal?: HcTerminal; address?: string }>("terminal.run", {
        argv: ["sh", "-c", 'exec "${SHELL:-/bin/sh}" -l'],
        size: { cols: 120, rows: 32 },
        no_parent: true,
        bg: true,
      })
      const addr = r.terminal?.address ?? r.address
      await refresh()
      if (addr) setOpen(addr)
    } catch (e) {
      setError(describe(e))
    }
  }
  return (
    <Section
      title="Terminals"
      end={
        <>
          <Button size="sm" variant="primary" onClick={() => void create()}>
            New terminal
          </Button>
          <Button size="sm" icon="refresh" onClick={() => void refresh()}>
            Refresh
          </Button>
        </>
      }
    >
      <Show when={error()}>
        <Callout tone="warn">{error()}</Callout>
      </Show>
      <Table
        rows={list()}
        key={(t: HcTerminal) => t.address}
        onOpen={(t: HcTerminal) => setOpen(t.address)}
        columns={[
          { key: "address", title: "Terminal", value: (t: HcTerminal) => t.title || t.name || t.address },
          { key: "argv", title: "Program", value: (t: HcTerminal) => (t.argv ?? []).join(" ") },
          { key: "state", title: "State" },
        ]}
        menu={(t: HcTerminal) => [
          { label: "Open", run: () => setOpen(t.address) },
          {
            label: "Kill",
            danger: true,
            run: () => void conn.rpc("terminal.kill", { terminal: t.address }).then(refresh, (e) => setError(describe(e))),
          },
        ]}
      />
      <Show when={open()} keyed>
        {(addr) => <HerdrTerminal conn={conn} terminal={addr} />}
      </Show>
    </Section>
  )
}

function HerdrTerminal(p: { conn: HcConnection; terminal: string }) {
  const [stream, setStream] = createSignal<TerminalStream>()
  const [error, setError] = createSignal<string>()
  let close: (() => void) | undefined
  let gone = false
  p.conn.attach(p.terminal).then(
    (a) => {
      if (gone) return a.close()
      close = a.close
      setStream(a.stream)
    },
    (e) => setError(describe(e)),
  )
  onCleanup(() => {
    gone = true
    close?.()
  })
  return (
    <div class="rk-hc-term" style={{ height: "60vh" }}>
      <Show when={error()}>
        <Callout tone="warn">{error()}</Callout>
      </Show>
      <Show when={stream()} keyed>
        {(s) => <KitTerminal label={`Terminal ${p.terminal}`} stream={s} autoFocus />}
      </Show>
    </div>
  )
}
