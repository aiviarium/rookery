// A host's remote desktop, drawn in the console: the shared desktop of workstation/desktop (VNC on the host's
// loopback), through the hub with rookery.host@1 Network.connect, in noVNC's RFB client (vnc.ts). It needs nothing
// of the shell but the session, so it works in every Sparrow shell. Below it: the RDP login of
// workstation/remote-desktop for native clients (`rookery desktop`), and the ports the host's features declare.

import type { FieldSpec, Ref } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, Control, Empty, Flow, Props, RailButton, State, Table, ViewRail } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, onCleanup, Show } from "solid-js"
import type { ForwardPort } from "../api"
import { load } from "../load"
import { DesktopViewer, type FitMode, loadNovnc, type RfbFactory, type ViewerState } from "../vnc"
import { CopyBlock, type Ctx, copy, immersive as inImmersive, kinds, Loading, Page, Section, useAction } from "./common"

/** Where workstation/remote-desktop keeps its username and password, below the agent's home. */
export const DESKTOP_CREDENTIAL = ".config/rookery/remote-desktop"
/** Where workstation/desktop keeps the shared desktop's VNC password. */
export const VNC_PASSWORD = ".config/tigervnc/password"
/** The feature whose VNC server the viewer shows. */
export const DESKTOP_FEATURE = "workstation/desktop"

/** The username= and password= lines of the credential file. */
export function parseCredential(text: string): { username: string; password: string } | undefined {
  const m: Record<string, string> = {}
  for (const l of text.split(/\r?\n/)) {
    const i = l.indexOf("=")
    if (i > 0) m[l.slice(0, i)] = l.slice(i + 1)
  }
  return m.username && m.password ? { username: m.username, password: m.password } : undefined
}

const FIT_KEY = "rookery.desktop.fit"
const FIT: FieldSpec = {
  key: "fit",
  kind: "enum",
  segmented: true,
  options: [
    { value: "fit", label: "Scale to fit" },
    { value: "remote", label: "Resize desktop" },
    { value: "actual", label: "1:1" },
  ],
}

function savedFit(): FitMode {
  try {
    const v = localStorage.getItem(FIT_KEY)
    return v === "remote" || v === "actual" ? v : "fit"
  } catch {
    return "fit"
  }
}

function saveFit(v: FitMode): void {
  try {
    localStorage.setItem(FIT_KEY, v)
  } catch {
    // a per-viewer convenience only
  }
}

const STATE: Record<ViewerState, { tone: "ok" | "neutral" | "warn" | "danger"; text: string }> = {
  idle: { tone: "neutral", text: "Disconnected" },
  connecting: { tone: "neutral", text: "Connecting…" },
  connected: { tone: "ok", text: "Connected" },
  password: { tone: "warn", text: "Needs the password" },
  reconnecting: { tone: "warn", text: "Reconnecting…" },
  failed: { tone: "danger", text: "Not connected" },
}

/**
 * Adds workstation/desktop to the host's profile, when it is not there yet, and applies it. A managed host takes no
 * features, so its profile has to change first.
 */
export async function addDesktop(ctx: Ctx, host: string): Promise<{ id: string; kind: string }> {
  const p = await ctx.api.profiles.get(host)
  if (p.type === "managed") throw new Error("a managed host takes no features: make it a workstation in its profile first")
  if (!p.features.some((f) => f.feature === DESKTOP_FEATURE)) {
    await ctx.api.profiles.put(host, p.revision, {
      type: p.type,
      features: [...p.features, { feature: DESKTOP_FEATURE, config: {} }],
      settings: p.settings,
    })
  }
  return ctx.api.hosts.apply(host)
}

/** The viewer: the desktop's canvas, its controls, and a mode that gives it the whole window. */
const FIT_NEXT: Record<FitMode, FitMode> = { fit: "remote", remote: "actual", actual: "fit" }
const FIT_TEXT: Record<FitMode, string> = { fit: "Scaled to fit", remote: "Desktop resized to the view", actual: "1:1" }

/**
 * A host's shared desktop. `compact` is the immersive layout: the desktop fills what it is given, with its controls
 * as a column of icons on its right.
 */
export function DesktopView(p: {
  ctx: Ctx
  host: string
  name: string
  port: number
  rfb?: () => Promise<RfbFactory>
  compact?: boolean
}) {
  const h = p.ctx.api.host(p.host)
  const [tick, setTick] = createSignal(0)
  const [immersive, setImmersive] = createSignal(false)
  const [focused, setFocused] = createSignal(false)
  // RFB draws into this element. It moves between the tab and the full window, and the connection stays.
  const stage = document.createElement("div")
  stage.dataset.desktop = p.host
  Object.assign(stage.style, { width: "100%", height: "100%", background: "var(--sp-raised)" })
  stage.addEventListener("focusin", () => setFocused(true))
  stage.addEventListener("focusout", () => setFocused(false))
  // The agent's home is the host's first file root; Files.read acts as the agent.
  const readPassword = async () => {
    const base = (await h.status()).roots[0]?.path
    if (!base) return undefined
    return new TextDecoder().decode((await h.read(`${base}/${VNC_PASSWORD}`)).data).trim() || undefined
  }
  const viewer = new DesktopViewer(stage, {
    open: () => h.connect(p.port),
    password: readPassword,
    rfb: p.rfb ?? loadNovnc,
    onChange: () => setTick((t) => t + 1),
  })
  viewer.mode = savedFit()
  void viewer.connect()
  onCleanup(() => viewer.disconnect())
  const v = <T,>(f: () => T) => {
    tick()
    return f()
  }
  const state = () => v(() => viewer.state)
  const live = () => state() === "connected"
  let tabSlot: HTMLDivElement | undefined
  const enter = () => setImmersive(true)
  const leave = () => {
    tabSlot?.appendChild(stage)
    setImmersive(false)
    queueMicrotask(() => viewer.focus())
  }
  const askPassword = async () => {
    const pw = await p.ctx.ui.prompt({
      title: "VNC password",
      body: `The shared desktop's password is in the agent's ~/${VNC_PASSWORD} on the host.`,
      field: { key: "password", kind: "secret", required: true },
      confirm: "Connect",
    })
    if (typeof pw === "string" && pw) viewer.sendPassword(pw)
  }
  const paste = async () => {
    let text: string | undefined
    try {
      text = await navigator.clipboard.readText()
    } catch {
      text = undefined
    }
    if (text === undefined) {
      const typed = await p.ctx.ui.prompt({
        title: "Send text to the desktop's clipboard",
        body: "The console may not read your clipboard here: paste the text below.",
        field: { key: "text", kind: "longtext" },
        confirm: "Send",
      })
      text = typeof typed === "string" ? typed : undefined
    }
    if (text) {
      viewer.paste(text)
      p.ctx.ui.toast({ title: "On the desktop's clipboard", tone: "ok", duration: 2000 })
    }
  }
  const remoteClipboard = () => v(() => viewer.clipboard)

  const controls = () => (
    <div style={{ display: "flex", "flex-wrap": "wrap", gap: "8px", "align-items": "center" }}>
      <State tone={STATE[state()].tone}>{STATE[state()].text}</State>
      <Show when={live()}>
        <span class="sp-muted sp-small">{focused() ? "Keys go to the desktop" : "Click the desktop to type"}</span>
      </Show>
      <span style={{ flex: "1" }} />
      <Control
        id={`desktop-fit-${p.host}`}
        spec={FIT}
        value={v(() => viewer.mode)}
        onChange={(m) => {
          viewer.setMode(m as FitMode)
          saveFit(m as FitMode)
        }}
      />
      <Show
        when={state() !== "idle" && state() !== "failed"}
        fallback={
          <Button size="sm" variant="primary" icon="refresh" onClick={() => void viewer.connect()}>
            {state() === "failed" ? "Reconnect" : "Connect"}
          </Button>
        }
      >
        <Button size="sm" onClick={() => viewer.disconnect()}>
          Disconnect
        </Button>
      </Show>
      <Button size="sm" disabled={!live()} onClick={() => viewer.ctrlAltDel()}>
        Ctrl+Alt+Del
      </Button>
      <Button size="sm" disabled={!live()} title="Puts your clipboard's text on the desktop's" onClick={() => void paste()}>
        Paste
      </Button>
      <Button
        size="sm"
        icon="copy"
        disabled={!remoteClipboard()}
        title="Copies what the desktop last put on its clipboard"
        onClick={() => void copy(p.ctx, remoteClipboard() ?? "", "The desktop's clipboard is on yours")}
      >
        Copy
      </Button>
      <Show when={!immersive()}>
        <Button size="sm" icon="external" onClick={enter}>
          Full window
        </Button>
      </Show>
    </div>
  )
  const notice = () => (
    <>
      <Show when={state() === "password"}>
        <Callout
          tone="warn"
          title="The desktop asks for its password"
          actions={
            <Button size="sm" onClick={() => void askPassword()}>
              Enter it
            </Button>
          }
        >
          The console could not read it from the host.
        </Callout>
      </Show>
      <Show when={(state() === "failed" || state() === "reconnecting") && v(() => viewer.message)}>
        {(m) => <Callout tone={state() === "failed" ? "danger" : "warn"}>{m()}</Callout>}
      </Show>
    </>
  )

  const setFit = (m: FitMode) => {
    viewer.setMode(m)
    saveFit(m)
  }
  // In the immersive renderer the controls are tiles on its rail, beside the host's actions.
  const rail = () => (
    <ViewRail>
      <RailButton
        icon="fit"
        label={`${FIT_TEXT[v(() => viewer.mode)]}; next: ${FIT_TEXT[FIT_NEXT[v(() => viewer.mode)]]}`}
        onClick={() => setFit(FIT_NEXT[viewer.mode])}
      />
      <Show
        when={state() !== "idle" && state() !== "failed"}
        fallback={<RailButton icon="refresh" label={`${STATE[state()].text}: connect`} onClick={() => void viewer.connect()} />}
      >
        <RailButton
          icon="power"
          label={`${STATE[state()].text}: disconnect`}
          pressed={live()}
          onClick={() => viewer.disconnect()}
        />
      </Show>
      <RailButton icon="keyboard" label="Send Ctrl+Alt+Del" disabled={!live()} onClick={() => viewer.ctrlAltDel()} />
      <RailButton icon="clipboard" label="Paste your clipboard to the desktop" disabled={!live()} onClick={() => void paste()} />
      <RailButton
        icon="copy"
        label="Copy the desktop's clipboard"
        disabled={!remoteClipboard()}
        onClick={() => void copy(p.ctx, remoteClipboard() ?? "", "The desktop's clipboard is on yours")}
      />
      <RailButton icon="expand" label="Full window" onClick={enter} />
    </ViewRail>
  )

  return (
    <>
      <Show when={p.compact}>
        <div style={{ display: "flex", flex: "1", "min-height": "0" }}>
          <div
            style={{
              position: "relative",
              flex: "1",
              "min-width": "0",
              "border-radius": "var(--sp-radius-lg)",
              overflow: "hidden",
              background: "var(--sp-raised)",
            }}
          >
            <div style={{ position: "absolute", top: "12px", left: "12px", right: "12px", "z-index": "1" }}>{notice()}</div>
            <div
              ref={(el: HTMLDivElement) => {
                tabSlot = el
                if (!immersive()) el.appendChild(stage)
              }}
              role="application"
              aria-label={`The desktop of ${p.name}`}
              style={{ display: immersive() ? "none" : "block", width: "100%", height: "100%" }}
            />
          </div>
          {rail()}
        </div>
      </Show>
      <div style={{ display: p.compact ? "none" : "flex", "flex-direction": "column", gap: "8px" }}>
        {controls()}
        {notice()}
        <div
          ref={(el: HTMLDivElement) => {
            if (p.compact) return
            tabSlot = el
            if (!immersive()) el.appendChild(stage)
          }}
          role="application"
          aria-label={`The desktop of ${p.name}`}
          style={{
            display: immersive() ? "none" : "block",
            height: "min(72vh, 900px)",
            "min-height": "320px",
            "border-radius": "var(--sp-radius)",
            overflow: "hidden",
          }}
        />
        <Show when={immersive()}>
          <div class="sp-muted sp-pad">The desktop is open in the full window.</div>
        </Show>
      </div>
      {/* size full is in Sparrow's kit from rookery-prereqs on; an older kit draws a column without a maximum width. */}
      <Flow open={immersive()} onClose={leave} closeLabel="Leave full window" title={`${p.name}: desktop`} size={"full" as never}>
        <div style={{ display: "flex", "flex-direction": "column", gap: "8px", flex: "1", "min-height": "0" }}>
          {controls()}
          {notice()}
          <div
            ref={(el: HTMLDivElement) => {
              el.appendChild(stage)
              queueMicrotask(() => viewer.focus())
            }}
            role="application"
            aria-label={`The desktop of ${p.name}`}
            style={{ flex: "1", "min-height": "calc(100vh - 140px)", "border-radius": "var(--sp-radius)", overflow: "hidden" }}
          />
        </div>
      </Flow>
    </>
  )
}

export function remoteDesktopView(ctx: Ctx, opts: { rfb?: () => Promise<RfbFactory> } = {}) {
  return function HostDesktop(p: { target: Ref }) {
    const id = p.target.id
    const h = ctx.api.host(id)
    const name = () => p.target.label ?? id
    const ports = load(() => (h.reachable() ? h.ports() : Promise.resolve([] as ForwardPort[])))
    const readText = async (rel: string) => {
      try {
        const base = (await h.status()).roots[0]?.path
        return base ? new TextDecoder().decode((await h.read(`${base}/${rel}`)).data) : undefined
      } catch {
        return undefined
      }
    }
    const credential = load(async () => (h.reachable() ? parseCredential((await readText(DESKTOP_CREDENTIAL)) ?? "") : undefined))
    const act = useAction(ctx)
    const vnc = () => ports.value()?.find((x) => x.protocol === "vnc")
    const rdp = () => ports.value()?.find((x) => x.protocol === "rdp")
    const add = () =>
      act.run("Adding the shared desktop", async () => {
        const ok = await ctx.ui.confirm({
          title: `Add the shared desktop to ${name()}?`,
          body: `This adds ${DESKTOP_FEATURE} to the host's profile and applies it.`,
          confirm: "Add and apply",
        })
        if (!ok) return
        const j = await addDesktop(ctx, id)
        ctx.ui.toast({
          title: "Applying the profile",
          description: "The desktop shows here once the job is done.",
          tone: "info",
          action: { label: "Follow", run: () => ctx.ui.nav.open({ kind: kinds(ctx.ns).job, id: j.id, label: j.kind }) },
        })
      })

    return (
      <Page label="Remote desktop" fill={inImmersive(ctx)}>
        <Loading data={ports} what="the host's ports">
          {(list) => (
            <>
              <Show
                when={vnc()}
                fallback={
                  <Empty icon="overview" title="No shared desktop">
                    <p>
                      The console draws the desktop of {DESKTOP_FEATURE}: one XFCE session as the agent, in TigerVNC on the host's
                      loopback, which those with use on the host reach through the hub.
                    </p>
                    <div style={{ display: "flex", gap: "8px", "justify-content": "center", "flex-wrap": "wrap" }}>
                      <Button variant="primary" busy={act.busy()} disabled={!h.reachable()} onClick={() => void add()}>
                        Add it to the profile
                      </Button>
                      <Button onClick={() => ctx.ui.nav.setView(`${ctx.ns}.host.profile`)}>Open the profile</Button>
                    </div>
                  </Empty>
                }
              >
                {(port) => (
                  <Show
                    when={!inImmersive(ctx)}
                    fallback={<DesktopView ctx={ctx} host={id} name={name()} port={port().port} rfb={opts.rfb} compact />}
                  >
                    <Section title="Shared desktop">
                      <DesktopView ctx={ctx} host={id} name={name()} port={port().port} rfb={opts.rfb} />
                    </Section>
                  </Show>
                )}
              </Show>
              {/* RDP and the ports are the console's detail: the immersive renderer shows the desktop only. */}
              <Show when={rdp() && !inImmersive(ctx)}>
                <Section title="RDP" sub="A desktop session of its own, for a native RDP client (workstation/remote-desktop)">
                  <Show when={credential.value()}>
                    {(c) => (
                      <Props
                        items={[
                          { label: "Username", value: c().username, mono: true },
                          { label: "Password", value: `in the agent's ~/${DESKTOP_CREDENTIAL}` },
                        ]}
                      />
                    )}
                  </Show>
                  <CopyBlock ctx={ctx} text={`rookery desktop ${name()}`} label="the command" />
                </Section>
              </Show>
              <Show when={list.length && !inImmersive(ctx)}>
                <details>
                  <summary class="sp-muted" style={{ cursor: "pointer" }}>
                    Ports the host's features declare
                  </summary>
                  <Section title="Ports" sub="rookery forward reaches any of them from a terminal">
                    <Table
                      rows={list}
                      key={(x) => String(x.port)}
                      columns={[
                        { key: "port", title: "Port", value: (x) => String(x.port) },
                        { key: "label", title: "What" },
                        { key: "protocol", title: "Speaks" },
                        { key: "feature", title: "Feature" },
                      ]}
                    />
                    <For each={list.slice(0, 1)}>
                      {(x) => <CopyBlock ctx={ctx} text={`rookery forward ${name()} ${x.name}`} label="the command" />}
                    </For>
                  </Section>
                </details>
              </Show>
            </>
          )}
        </Loading>
      </Page>
    )
  }
}
