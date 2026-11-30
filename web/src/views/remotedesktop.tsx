// A host's remote desktop: the ports its features declare (rookery.host@1 Network.ports), reached through the hub.
// In the Sparrow desktop app, with the hub reached through it, Desktop.forward opens a local port and the system's
// RDP client (or a browser, for noVNC) on it; elsewhere the view says how to with `rookery desktop`.

import type { Ref } from "@aiviarium/sparrow-client/ui"
import { Button, Callout, Empty, Props, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal, For, Show } from "solid-js"
import type { ForwardPort } from "../api"
import { load } from "../load"
import type { Call } from "../rpc"
import { describe } from "../rpc"
import { CopyBlock, type Ctx, copy, Loading, Page, Section, useAction } from "./common"

/** Where workstation/remote-desktop keeps its username and password, below the agent's home. */
export const DESKTOP_CREDENTIAL = ".config/rookery/remote-desktop"
/** Where workstation/desktop keeps the shared desktop's VNC password. */
export const VNC_PASSWORD = ".config/tigervnc/password"

/** The username= and password= lines of the credential file. */
export function parseCredential(text: string): { username: string; password: string } | undefined {
  const m: Record<string, string> = {}
  for (const l of text.split(/\r?\n/)) {
    const i = l.indexOf("=")
    if (i > 0) m[l.slice(0, i)] = l.slice(i + 1)
  }
  return m.username && m.password ? { username: m.username, password: m.password } : undefined
}

/** A .rdp file for the forward, which Windows App, mstsc, Remmina and FreeRDP open; {address} is the forward's. */
export function rdpFile(username: string): string {
  return [
    "full address:s:{address}",
    `username:s:${username}`,
    "authentication level:i:0",
    "prompt for credentials:i:0",
    "screen mode id:i:1",
    "dynamic resolution:i:1",
    "redirectclipboard:i:1",
    "audiomode:i:0",
    "autoreconnection enabled:i:1",
    "",
  ].join("\r\n")
}

/** The noVNC page on a forward, connecting at once and resizing the shared desktop to the window. */
export const NOVNC_URL = "http://{address}/vnc.html?autoconnect=1&resize=remote&reconnect=1"

interface Forward {
  port: number
  call: Call
  address: () => string | undefined
  error: () => string | undefined
}

export function remoteDesktopView(ctx: Ctx) {
  // The forwards outlive the view: leaving the tab keeps a desktop open.
  const forwards = new Map<string, Forward>()
  const [version, setVersion] = createSignal(0)
  const bump = () => setVersion((v) => v + 1)

  const start = (host: string, port: number, open: { url?: string; file?: string; fileName?: string }) => {
    const key = `${host}:${port}`
    forwards.get(key)?.call.cancel()
    const [address, setAddress] = createSignal<string>()
    const [error, setError] = createSignal<string>()
    const call = ctx.api.desktop.forward(host, port, open)
    forwards.set(key, { port, call, address, error })
    bump()
    void (async () => {
      try {
        for await (const ev of call) {
          const e = ev as { kind: string; address: string; message?: string }
          if (e.kind === "listening") setAddress(e.address)
          if (e.kind === "failed") setError(e.message)
        }
      } catch (e) {
        setError(describe(e))
      } finally {
        if (forwards.get(key)?.call === call) forwards.delete(key)
        bump()
      }
    })()
  }
  const stop = (host: string, port: number) => {
    forwards.get(`${host}:${port}`)?.call.cancel()
    forwards.delete(`${host}:${port}`)
    bump()
  }
  const running = (host: string, port: number) => {
    version()
    return forwards.get(`${host}:${port}`)
  }

  return function HostDesktop(p: { target: Ref }) {
    const id = p.target.id
    const h = ctx.api.host(id)
    const name = () => p.target.label ?? id
    const ports = load(() => (h.reachable() ? h.ports() : Promise.resolve([] as ForwardPort[])))
    // The agent's home is the host's first file root; Files.read acts as the agent.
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
    const rdp = () => ports.value()?.find((x) => x.protocol === "rdp")
    const novnc = () => ports.value()?.find((x) => x.protocol === "http" && x.name === "novnc")
    const inApp = () => ctx.api.desktop.available()

    const openRdp = (port: ForwardPort) =>
      act.run("Opening the remote desktop", async () => {
        if (!credential.value()) await credential.reload()
        const c = credential.value()
        if (!c) throw new Error(`${DESKTOP_CREDENTIAL} is missing on the host: apply its profile again`)
        await copy(ctx, c.password, "The password is on the clipboard")
        start(id, port.port, { file: rdpFile(c.username), fileName: `${name()}.rdp` })
      })
    const openNoVnc = (port: ForwardPort) =>
      act.run("Opening the shared desktop", async () => {
        const pw = (await readText(VNC_PASSWORD))?.trim()
        if (pw) await copy(ctx, pw, "The VNC password is on the clipboard")
        start(id, port.port, { url: NOVNC_URL })
      })

    return (
      <Page label="Remote desktop">
        <Loading data={ports} what="the host's ports">
          {(list) => (
            <>
              <Show
                when={rdp()}
                fallback={
                  <Empty icon="overview" title="No remote desktop">
                    Add workstation/remote-desktop to the host's profile and apply it: it runs an RDP server on the host's
                    loopback, which only those with use on the host reach, through the hub.
                  </Empty>
                }
              >
                {(port) => (
                  <Section title="Remote desktop" sub="RDP to an XFCE session as the agent, through the hub">
                    <Show when={credential.value()}>
                      {(c) => (
                        <Props
                          items={[
                            { label: "Username", value: c().username, mono: true },
                            { label: "Password", value: "copied to the clipboard when you open it" },
                          ]}
                        />
                      )}
                    </Show>
                    <Show
                      when={inApp()}
                      fallback={
                        <>
                          <Callout tone="neutral" title="Open it from this computer">
                            The console reaches a desktop only in the Sparrow desktop app with the hub reached through this
                            computer. From a terminal, this opens your RDP client (FreeRDP, Remmina, mstsc or Windows App) on it:
                          </Callout>
                          <CopyBlock ctx={ctx} text={`rookery desktop ${name()}`} label="the command" />
                        </>
                      }
                    >
                      <Show
                        when={running(id, port().port)}
                        fallback={
                          <Button variant="primary" busy={act.busy()} onClick={() => void openRdp(port())}>
                            Open remote desktop
                          </Button>
                        }
                      >
                        {(f) => (
                          <>
                            <Show when={f().error()}>{(e) => <Callout tone="warn">{e()}</Callout>}</Show>
                            <Props items={[{ label: "Forwarded at", value: f().address() ?? "starting…", mono: true }]} />
                            <Button onClick={() => stop(id, port().port)}>Stop</Button>
                          </>
                        )}
                      </Show>
                    </Show>
                  </Section>
                )}
              </Show>
              <Show when={novnc() && inApp()}>
                <Section title="Shared desktop" sub="The agent's own display, in a browser (noVNC)">
                  <Show
                    when={running(id, novnc()!.port)}
                    fallback={
                      <Button busy={act.busy()} onClick={() => void openNoVnc(novnc()!)}>
                        Watch in a browser
                      </Button>
                    }
                  >
                    {(f) => (
                      <>
                        <Props items={[{ label: "Forwarded at", value: f().address() ?? "starting…", mono: true }]} />
                        <Button onClick={() => stop(id, novnc()!.port)}>Stop</Button>
                      </>
                    )}
                  </Show>
                </Section>
              </Show>
              <Show when={list.length}>
                <Section title="Ports" sub="What the host's features declare; rookery forward reaches any of them">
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
              </Show>
            </>
          )}
        </Loading>
      </Page>
    )
  }
}
