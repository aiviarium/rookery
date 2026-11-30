import { afterEach, expect, describe as group, test } from "bun:test"
import type { Call, Rpc } from "../src/rpc"
import { NOVNC_URL, parseCredential, rdpFile, remoteDesktopView } from "../src/views/remotedesktop"
import { FakeRpc, HOST_HEX, HOST_ID } from "./fake"
import { button, type Drawn, draw, NS, text, until } from "./render"

let drawn: Drawn[] = []
afterEach(() => {
  for (const d of drawn) d.dispose()
  drawn = []
  document.body.innerHTML = ""
})

const target = { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }
const enc = new TextEncoder()

/** A host with workstation/remote-desktop applied, its credential file in the agent's home (/srv here). */
class DesktopRpc extends FakeRpc {
  forwards: { facet: string; method: string; input: unknown; cancelled: boolean }[] = []
  constructor(withPorts = true, inApp = false) {
    super()
    this.onHost("Network.ports", () =>
      withPorts
        ? [
            { feature: "workstation/remote-desktop", port: 3389, name: "rdp", label: "Remote desktop (RDP)", protocol: "rdp" },
            { feature: "workstation/desktop", port: 6080, name: "novnc", label: "noVNC", protocol: "http" },
          ]
        : [],
    )
    if (inApp) {
      this.local = {
        has: (f: string) => f === "desktop",
        qualify: (f: string) => `work/${f}`,
        open: (facet: string, method: string, input?: unknown) => {
          const rec = { facet, method, input, cancelled: false }
          this.forwards.push(rec)
          let stop = () => {}
          const ended = new Promise<void>((ok) => {
            stop = ok
          })
          return {
            async *[Symbol.asyncIterator]() {
              yield { kind: "listening", address: "127.0.0.1:40000" }
              await ended
            },
            result: async () => null,
            bytes: async () => new Uint8Array(),
            async *byteChunks() {},
            sendBytes: async () => {},
            cancel() {
              rec.cancelled = true
              stop()
            },
          } as Call
        },
      }
    }
  }
  local?: Rpc["local"]

  override open(facet: string, method: string, input?: unknown, opts?: { timeoutMs?: number }): Call {
    if (method !== "Files.read") return super.open(facet, method, input, opts)
    this.calls.push({ facet, method, input })
    const path = (input as { path: string }).path
    const data = path === "/srv/.config/rookery/remote-desktop" ? enc.encode("username=agent\npassword=s3cret\n") : undefined
    return {
      async *[Symbol.asyncIterator]() {},
      result: async () => {
        if (!data) throw Object.assign(new Error("no such file"), { status: 5 })
        return { info: { path, kind: "file", size: data.length, mode: 0o600, modifiedAt: new Date() }, data: 1 }
      },
      bytes: async () => data ?? new Uint8Array(),
      async *byteChunks() {},
      sendBytes: async () => {},
      cancel() {},
    }
  }
}

group("remote desktop", () => {
  test("parses the credential and writes a .rdp file without the password", () => {
    expect(parseCredential("username=agent\npassword=a=b\n")).toEqual({ username: "agent", password: "a=b" })
    expect(parseCredential("username=agent\n")).toBeUndefined()
    const f = rdpFile("agent")
    expect(f).toContain("full address:s:{address}\r\n")
    expect(f).toContain("username:s:agent\r\n")
    expect(f).toContain("dynamic resolution:i:1")
    expect(f).not.toContain("password")
  })

  test("says how to add it when no feature declares an RDP port", async () => {
    const d = draw((c) => remoteDesktopView(c), target, new DesktopRpc(false))
    drawn.push(d)
    await until(() => text(d.el).includes("No remote desktop"), "the empty state")
    expect(text(d.el)).toContain("workstation/remote-desktop")
  })

  test("outside the desktop app it gives the command", async () => {
    const d = draw((c) => remoteDesktopView(c), target, new DesktopRpc(true, false))
    drawn.push(d)
    await until(() => text(d.el).includes("rookery desktop web-1"), "the command")
    await until(() => text(d.el).includes("agent"), "the username")
    expect(text(d.el)).not.toContain("s3cret")
  })

  test("in the desktop app it forwards the port and opens the .rdp file", async () => {
    const fake = new DesktopRpc(true, true)
    const d = draw((c) => remoteDesktopView(c), target, fake)
    drawn.push(d)
    await until(() => text(d.el).includes("Open remote desktop") && text(d.el).includes("agent"), "the button")
    button(d.el, "Open remote desktop").click()
    await until(() => fake.forwards.length === 1, "Desktop.forward")
    const f = fake.forwards[0]!
    expect(f.facet).toBe("desktop")
    expect(f.method).toBe("Desktop.forward")
    expect(f.input).toMatchObject({
      facet: `work/host.${HOST_HEX}`,
      method: "Network.connect",
      args: { port: "3389" },
      openFileName: "web-1.rdp",
    })
    expect((f.input as { openFile: string }).openFile).toContain("username:s:agent")
    await until(() => text(d.el).includes("127.0.0.1:40000"), "the forward's address")
    button(d.el, "Stop").click()
    await until(() => f.cancelled && text(d.el).includes("Open remote desktop"), "the forward stopped")

    button(d.el, "Watch in a browser").click()
    await until(() => fake.forwards.length === 2, "the noVNC forward")
    expect(fake.forwards[1]!.input).toMatchObject({ args: { port: "6080" }, openUrl: NOVNC_URL })
  })
})
