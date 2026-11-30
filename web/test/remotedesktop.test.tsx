import { afterEach, expect, describe as group, test } from "bun:test"
import type { Call } from "../src/rpc"
import { Code, RpcError } from "../src/rpc"
import { DESKTOP_FEATURE, parseCredential, remoteDesktopView } from "../src/views/remotedesktop"
import { type ByteCall, DesktopViewer, INPUT_TOKEN, type RfbFactory, type RfbLike, StreamChannel } from "../src/vnc"
import { FakeRpc, HOST_HEX, HOST_ID } from "./fake"
import { button, type Drawn, draw, NS, text, until } from "./render"

let drawn: Drawn[] = []
afterEach(() => {
  for (const d of drawn) d.dispose()
  drawn = []
  document.body.innerHTML = ""
})

const enc = new TextEncoder()
const dec = new TextDecoder()
const tick = () => new Promise<void>((ok) => setTimeout(ok, 0))

/** A Network.connect call the test drives: it pushes the host's bytes, ends or fails it, and sees what was sent. */
class StreamCall implements ByteCall {
  sent: { token: number; data: string; fin?: boolean }[] = []
  cancelled = false
  private chunks: Uint8Array[] = []
  private end: { error?: unknown } | undefined
  private wake: () => void = () => {}

  push(s: string) {
    this.chunks.push(enc.encode(s))
    this.wake()
  }
  finish(error?: unknown) {
    this.end = { error }
    this.wake()
  }
  async *byteChunks(token: number): AsyncIterable<Uint8Array> {
    expect(token).toBe(0)
    for (;;) {
      const c = this.chunks.shift()
      if (c) {
        yield c
        continue
      }
      if (this.end) {
        if (this.end.error) throw this.end.error
        return
      }
      if (this.cancelled) throw new RpcError(Code.cancelled, "cancelled")
      await new Promise<void>((ok) => {
        this.wake = ok
      })
    }
  }
  async sendBytes(token: number, data: Uint8Array, fin?: boolean) {
    this.sent.push({ token, data: dec.decode(data), fin })
  }
  cancel() {
    this.cancelled = true
    this.wake()
  }
}

/** RFB as the viewer uses it: the test fires its events; it records what the viewer asked of it. */
class FakeRfb implements RfbLike {
  scaleViewport = false
  resizeSession = false
  clipViewport = true
  focusOnClick = false
  showDotCursor = false
  did: string[] = []
  pasted: string[] = []
  credentials: { password?: string }[] = []
  private events = new EventTarget()
  constructor(
    readonly target: HTMLElement,
    readonly channel: StreamChannel,
    readonly options: { shared: boolean; credentials?: { password?: string } },
  ) {}
  addEventListener(type: string, f: (ev: CustomEvent) => void) {
    this.events.addEventListener(type, f as EventListener)
  }
  fire(type: string, detail?: unknown) {
    this.events.dispatchEvent(new CustomEvent(type, { detail }))
  }
  disconnect() {
    this.did.push("disconnect")
    this.channel.close()
    queueMicrotask(() => this.fire("disconnect", { clean: true }))
  }
  sendCredentials(c: { password?: string }) {
    this.credentials.push(c)
  }
  sendCtrlAltDel() {
    this.did.push("ctrlaltdel")
  }
  clipboardPasteFrom(text: string) {
    this.pasted.push(text)
  }
  focus() {
    this.did.push("focus")
  }
}

function fakeRfb() {
  const made: FakeRfb[] = []
  const factory: RfbFactory = (t, c, o) => {
    const r = new FakeRfb(t, c, o)
    made.push(r)
    return r
  }
  return { made, load: async () => factory }
}

group("the stream channel", () => {
  test("opens on the first byte, passes bytes each way in order, and closes", async () => {
    const call = new StreamCall()
    const ch = new StreamChannel(call)
    const events: string[] = []
    const got: string[] = []
    ch.onopen = () => events.push("open")
    ch.onmessage = (e) => {
      expect(e.data).toBeInstanceOf(ArrayBuffer)
      got.push(dec.decode(e.data))
    }
    ch.onclose = (e) => events.push(`close ${e.wasClean} ${e.code}`)
    expect(ch.readyState).toBe("connecting")
    ch.send(enc.encode("too early"))
    call.push("RFB 003.008\n")
    await tick()
    expect(ch.readyState).toBe("open")
    expect(events).toEqual(["open"])
    expect(got).toEqual(["RFB 003.008\n"])

    // RFB reuses its send buffer: what was sent is a copy.
    const buf = enc.encode("RFB 003.008\n")
    ch.send(buf)
    buf.fill(0)
    ch.send(new Uint8Array([1, 2]).buffer)
    await tick()
    expect(call.sent).toEqual([
      { token: INPUT_TOKEN, data: "RFB 003.008\n", fin: false },
      { token: INPUT_TOKEN, data: "\x01\x02", fin: false },
    ])
    expect(ch.sent).toBe(14)

    ch.close()
    expect(ch.readyState).toBe("closing")
    expect(call.cancelled).toBe(true)
    await tick()
    expect(ch.readyState).toBe("closed")
    expect(events).toEqual(["open", "close true 1000"])
  })

  test("says why it failed before the first byte", async () => {
    const call = new StreamCall()
    const ch = new StreamChannel(call)
    const events: string[] = []
    ch.onerror = () => events.push("error")
    ch.onclose = (e) => events.push(`close ${e.wasClean} ${e.reason}`)
    call.finish(new RpcError(Code.permissionDenied, "no feature applied on this host declares port 5901"))
    await tick()
    expect(ch.readyState).toBe("closed")
    expect(events[0]).toBe("error")
    expect(events[1]).toContain("close false You may not do this: no feature applied")
    expect((ch.error as RpcError).code).toBe(Code.permissionDenied)
  })

  test("a host that ends the stream closes it cleanly", async () => {
    const call = new StreamCall()
    const ch = new StreamChannel(call)
    const events: string[] = []
    ch.onclose = (e) => events.push(`close ${e.wasClean}`)
    call.push("x")
    call.finish()
    await tick()
    expect(events).toEqual(["close true"])
    expect(ch.error).toBeUndefined()
  })
})

group("the viewer", () => {
  const setup = (o: { password?: string; retries?: number } = {}) => {
    const rfb = fakeRfb()
    const calls: StreamCall[] = []
    const timers: (() => void)[] = []
    const v = new DesktopViewer(document.createElement("div"), {
      open: () => {
        const c = new StreamCall()
        calls.push(c)
        return c
      },
      password: async () => o.password,
      rfb: rfb.load,
      onChange: () => {},
      retries: o.retries ?? 2,
      setTimer: (f) => timers.push(f),
      clearTimer: () => {},
    })
    return { v, rfb, calls, timers }
  }

  test("connects with the password it read, and sets the fit", async () => {
    const s = setup({ password: "pw123456" })
    s.v.mode = "remote"
    await s.v.connect()
    expect(s.v.state).toBe("connecting")
    const r = s.rfb.made[0]!
    expect(r.options).toEqual({ shared: true, credentials: { password: "pw123456" } })
    expect(r.resizeSession).toBe(true)
    expect(r.scaleViewport).toBe(false)
    expect(r.clipViewport).toBe(false)
    expect(r.focusOnClick).toBe(true)
    r.fire("connect")
    expect(s.v.state).toBe("connected")
    s.v.setMode("fit")
    expect([r.scaleViewport, r.resizeSession]).toEqual([true, false])
    s.v.setMode("actual")
    expect([r.scaleViewport, r.resizeSession]).toEqual([false, false])
    r.fire("desktopname", { name: "agent's desktop" })
    r.fire("clipboard", { text: "from the desktop" })
    expect(s.v.name).toBe("agent's desktop")
    expect(s.v.clipboard).toBe("from the desktop")
    s.v.ctrlAltDel()
    s.v.paste("from here")
    expect(r.did).toContain("ctrlaltdel")
    expect(r.pasted).toEqual(["from here"])
    s.v.disconnect()
    expect(s.v.state).toBe("idle")
    expect(r.did).toContain("disconnect")
    await tick()
    expect(s.v.state).toBe("idle")
    expect(s.calls[0]!.cancelled).toBe(true)
  })

  test("asks for a password it could not read", async () => {
    const s = setup()
    await s.v.connect()
    const r = s.rfb.made[0]!
    expect(r.options.credentials).toBeUndefined()
    r.fire("credentialsrequired", { types: ["password"] })
    expect(s.v.state).toBe("password")
    s.v.sendPassword("typed")
    expect(r.credentials).toEqual([{ password: "typed" }])
    expect(s.v.state).toBe("connecting")
    r.fire("connect")
    expect(s.v.state).toBe("connected")
  })

  test("a refused login fails without trying again", async () => {
    const s = setup({ password: "wrong" })
    await s.v.connect()
    const r = s.rfb.made[0]!
    r.fire("securityfailure", { status: 1, reason: "Authentication failed" })
    r.fire("disconnect", { clean: false })
    expect(s.v.state).toBe("failed")
    expect(s.v.message).toContain("Authentication failed")
    expect(s.timers).toHaveLength(0)
  })

  test("fails at once when the stream fails before the desktop is up", async () => {
    const s = setup()
    await s.v.connect()
    const r = s.rfb.made[0]!
    s.calls[0]!.finish(new RpcError(Code.unavailable, "nothing answers on port 5901"))
    await tick()
    r.fire("disconnect", { clean: false })
    expect(s.v.state).toBe("failed")
    expect(s.v.message).toContain("nothing answers on port 5901")
    expect(s.timers).toHaveLength(0)
  })

  test("reconnects after a drop, a few times, then gives up", async () => {
    const s = setup({ password: "pw", retries: 2 })
    await s.v.connect()
    s.rfb.made[0]!.fire("connect")
    s.rfb.made[0]!.fire("disconnect", { clean: false })
    expect(s.v.state).toBe("reconnecting")
    expect(s.timers).toHaveLength(1)
    s.timers[0]!()
    await tick()
    expect(s.rfb.made).toHaveLength(2)
    expect(s.v.state).toBe("reconnecting")
    // It comes back: the count starts again.
    s.rfb.made[1]!.fire("connect")
    expect(s.v.state).toBe("connected")
    expect(s.v.attempt).toBe(0)
    for (let i = 1; i <= 3; i++) {
      s.rfb.made[i]!.fire("disconnect", { clean: false })
      if (i <= 2) {
        expect(s.v.state).toBe("reconnecting")
        s.timers.at(-1)!()
        await tick()
      }
    }
    expect(s.v.state).toBe("failed")
    expect(s.rfb.made).toHaveLength(4)
    // Reconnect by hand.
    await s.v.connect()
    expect(s.v.state).toBe("connecting")
    expect(s.rfb.made).toHaveLength(5)
  })

  test("events of a connection it let go are ignored", async () => {
    const s = setup({ password: "pw" })
    await s.v.connect()
    const old = s.rfb.made[0]!
    await s.v.connect()
    expect(old.did).toContain("disconnect")
    await tick()
    old.fire("connect")
    expect(s.v.state).toBe("connecting")
    s.rfb.made[1]!.fire("connect")
    expect(s.v.state).toBe("connected")
  })
})

const target = { target: { kind: `${NS}.host`, id: HOST_ID, label: "web-1" } }

type Port = { feature: string; port: number; name: string; label: string; protocol: string }

/** A host with these ports; its files: the RDP credential and the VNC password in the agent's home (/srv). */
class DesktopRpc extends FakeRpc {
  streams: { facet: string; input: unknown; call: StreamCall }[] = []
  constructor(ports: Port[]) {
    super()
    this.onHost("Network.ports", () => ports)
  }

  override open(facet: string, method: string, input?: unknown, opts?: { timeoutMs?: number }): Call {
    if (method === "Network.connect") {
      const call = new StreamCall()
      this.streams.push({ facet, input, call })
      return {
        async *[Symbol.asyncIterator]() {},
        result: async () => null,
        bytes: async () => new Uint8Array(),
        byteChunks: (t: number) => call.byteChunks(t),
        sendBytes: (t: number, d: Uint8Array, fin?: boolean) => call.sendBytes(t, d, fin),
        cancel: () => call.cancel(),
      }
    }
    if (method !== "Files.read") return super.open(facet, method, input, opts)
    this.calls.push({ facet, method, input })
    const path = (input as { path: string }).path
    const files: Record<string, string> = {
      "/srv/.config/rookery/remote-desktop": "username=agent\npassword=s3cret\n",
      "/srv/.config/tigervnc/password": "vncpass1\n",
    }
    const data = files[path] === undefined ? undefined : enc.encode(files[path])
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

const VNC: Port = { feature: DESKTOP_FEATURE, port: 5901, name: "vnc", label: "Shared desktop (VNC)", protocol: "vnc" }
const RDP: Port = {
  feature: "workstation/remote-desktop",
  port: 3389,
  name: "rdp",
  label: "Remote desktop (RDP)",
  protocol: "rdp",
}

group("the remote desktop tab", () => {
  test("parses the RDP credential", () => {
    expect(parseCredential("username=agent\npassword=a=b\n")).toEqual({ username: "agent", password: "a=b" })
    expect(parseCredential("username=agent\n")).toBeUndefined()
  })

  test("draws the shared desktop over Network.connect, with its controls and the full window", async () => {
    const fake = new DesktopRpc([VNC, RDP])
    const rfb = fakeRfb()
    const d = draw((c) => remoteDesktopView(c, { rfb: rfb.load }), target, fake)
    drawn.push(d)
    await until(() => rfb.made.length === 1, "the RFB client")
    const s = fake.streams[0]!
    expect(s.facet).toBe(`host.${HOST_HEX}`)
    expect(s.input).toEqual({ port: 5901, data: 1 })
    const r = rfb.made[0]!
    expect(r.options.credentials).toEqual({ password: "vncpass1" })
    expect(r.target.dataset.desktop).toBe(HOST_ID)
    await until(() => text(d.el).includes("Connecting"), "connecting")
    r.fire("connect")
    await until(() => text(d.el).includes("Connected"), "connected")
    expect(text(d.el)).toContain("Click the desktop to type")

    button(d.el, "Ctrl+Alt+Del").click()
    expect(r.did).toContain("ctrlaltdel")

    // The full window takes the same element, so the connection stays.
    button(d.el, "Full window").click()
    await until(() => !!document.body.querySelector(".sp-flow"), "the full window")
    const flow = document.body.querySelector<HTMLElement>(".sp-flow")!
    expect(flow.contains(r.target)).toBe(true)
    button(flow, "Leave full window").click()
    await until(() => !document.body.querySelector(".sp-flow"), "back in the tab")
    expect(d.el.contains(r.target)).toBe(true)
    expect(rfb.made).toHaveLength(1)

    // The RDP login for native clients, without its password; the ports in the details.
    expect(text(d.el)).toContain("rookery desktop web-1")
    await until(() => text(d.el).includes("agent"), "the username")
    expect(text(d.el)).not.toContain("s3cret")
    expect(text(d.el)).toContain("rookery forward web-1 vnc")

    button(d.el, "Disconnect").click()
    await until(() => text(d.el).includes("Disconnected"), "disconnected")
    expect(s.call.cancelled).toBe(true)
    button(d.el, "Connect").click()
    await until(() => rfb.made.length === 2, "connected again")
  })

  test("says what failed, and reconnects by hand", async () => {
    const fake = new DesktopRpc([VNC])
    const rfb = fakeRfb()
    const d = draw((c) => remoteDesktopView(c, { rfb: rfb.load }), target, fake)
    drawn.push(d)
    await until(() => rfb.made.length === 1, "the RFB client")
    fake.streams[0]!.call.finish(new RpcError(Code.unavailable, "nothing answers on port 5901"))
    await tick()
    rfb.made[0]!.fire("disconnect", { clean: false })
    await until(() => text(d.el).includes("nothing answers on port 5901"), "the error")
    button(d.el, "Reconnect").click()
    await until(() => rfb.made.length === 2, "the second try")
  })

  test("without the feature it offers to add it to the profile", async () => {
    const fake = new DesktopRpc([RDP])
    fake.w.profiles[0]!.type = "workstation"
    const puts: unknown[] = []
    fake.on("rookery.profiles", "Profiles.put", (r) => {
      puts.push(r)
      return { ...r.profile, host: r.host, revision: 2, updatedAt: new Date(), updatedBy: "user:ada" }
    })
    fake.on("rookery.hosts", "Actions.apply", () => ({ id: "job-9", kind: "apply" }) as never)
    const rfb = fakeRfb()
    const d = draw((c) => remoteDesktopView(c, { rfb: rfb.load }), target, fake)
    drawn.push(d)
    await until(() => text(d.el).includes("No shared desktop"), "the empty state")
    expect(text(d.el)).toContain(DESKTOP_FEATURE)
    expect(text(d.el)).toContain("rookery desktop web-1")
    button(d.el, "Add it to the profile").click()
    await until(() => fake.called("Actions.apply").length === 1, "the apply")
    expect(puts).toEqual([
      {
        host: HOST_ID,
        base: 1,
        profile: { type: "workstation", features: [{ feature: DESKTOP_FEATURE, config: {} }], settings: {} },
      },
    ])
    expect(d.toasts.at(-1)?.title).toBe("Applying the profile")
    expect(rfb.made).toHaveLength(0)
  })

  test("a managed host is told to change its type first", async () => {
    const fake = new DesktopRpc([])
    const d = draw((c) => remoteDesktopView(c, { rfb: fakeRfb().load }), target, fake)
    drawn.push(d)
    await until(() => text(d.el).includes("No shared desktop"), "the empty state")
    button(d.el, "Add it to the profile").click()
    await until(() => d.toasts.some((t) => t.tone === "danger"), "the error")
    expect(fake.called("Profiles.put")).toHaveLength(0)
  })
})
