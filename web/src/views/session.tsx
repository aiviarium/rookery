// A session on a host: a terminal drawn from the host's screen, or a process's output.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, State } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, onCleanup, onSettled, Show } from "solid-js"
import type { Screen, Session } from "../api"
import { load } from "../load"
import { fitSize, keyBytes, TerminalModel } from "../terminal"
import { type Ctx, Page, Section, useAction } from "./common"

const enc = new TextEncoder()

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
        <span style={{ background: "var(--sp-fg, #ddd)", color: "var(--sp-bg, #111)" }}>{pad[col]}</span>
        {pad.slice(col + 1)}
      </>
    )
  }
  return (
    <div style={{ display: "flex", "flex-direction": "column", gap: "8px", height: "100%" }}>
      <Show when={error() && !ended()}>
        <Callout tone="warn">{error()}</Callout>
      </Show>
      <Show when={ended()}>
        <Callout tone="info" title="The session ended">
          Its program exited; the last screen stays here.
        </Callout>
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
        class="sp-mono"
        onKeyDown={onKey}
        onPaste={onPaste}
        style={{
          flex: "1",
          "min-height": "320px",
          background: "#0b0b0b",
          color: "#e6e6e6",
          padding: "8px",
          "border-radius": "6px",
          overflow: "auto",
          "white-space": "pre",
          "font-size": "14px",
          "line-height": "17px",
          outline: "none",
        }}
      >
        <Show when={screen()} fallback={<span class="sp-muted">Connecting…</span>}>
          {(s) => <For each={s().lines}>{(text, i) => <div>{line(s(), i(), text) || " "}</div>}</For>}
        </Show>
      </div>
    </div>
  )
}

/** A process's output, read from its start. */
function ProcessOutput(p: { ctx: Ctx; host: string; session: Session }) {
  const h = p.ctx.api.host(p.host)
  const out = load(async () => new TextDecoder().decode((await h.output(p.session.id)).data))
  const timer = setInterval(() => void out.reload(), 1000)
  onCleanup(() => clearInterval(timer))
  return (
    <pre
      class="sp-mono sp-card"
      style={{ padding: "8px", "max-height": "70vh", overflow: "auto" }}
      role="log"
      aria-label="Output"
    >
      {out.value() ?? ""}
    </pre>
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
            <Button size="sm" variant="danger" busy={act.busy()} onClick={() => void close()}>
              Close session
            </Button>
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
