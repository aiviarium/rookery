import { expect, describe as group, test } from "bun:test"
import type { HostInfo, Screen } from "../src/api"
import { Api } from "../src/api"
import {
  actionBlocked,
  ago,
  argumentFields,
  argumentValues,
  atLeast,
  byProblems,
  bytes,
  joinCommands,
  labelsText,
  meshJoinCommand,
  parentPath,
  parseLabels,
  parsePrincipal,
  principalLabel,
  validHostName,
} from "../src/format"
import { Code, describe, hostRpc, prefixOf, RpcError } from "../src/rpc"
import { fitSize, keyBytes, TerminalModel } from "../src/terminal"
import { fromValue, toValue } from "../src/value"
import { FakeRpc, HOST_HEX, HOST_ID } from "./fake"

const dec = (b?: Uint8Array) => (b ? [...b] : undefined)

group("format", () => {
  test("bytes and ago", () => {
    expect(bytes(0)).toBe("0 B")
    expect(bytes(1536)).toContain("KiB")
    const now = new Date("2026-11-01T10:00:00Z")
    expect(ago(new Date("2026-11-01T09:59:30Z"), now)).toContain("s")
    expect(ago(undefined, now)).toBe("never")
  })
  test("principals", () => {
    expect(parsePrincipal("ada")).toBe("user:ada")
    expect(parsePrincipal("group:ops")).toBe("group:ops")
    expect(parsePrincipal("*")).toBe("*")
    expect(principalLabel("user:ada")).toBe("ada")
    expect(principalLabel("group:ops")).toContain("ops")
  })
  test("labels round trip", () => {
    const l = parseLabels("env=prod, team = web")
    expect(l).toEqual({ env: "prod", team: "web" })
    expect(parseLabels(labelsText(l))).toEqual(l)
  })
  test("host names", () => {
    expect(validHostName("web-1")).toBe(true)
    expect(validHostName("Web 1")).toBe(false)
    expect(validHostName("")).toBe(false)
  })
  test("paths", () => {
    expect(parentPath("/srv/a/b")).toBe("/srv/a")
    expect(parentPath("/srv")).toBe("/")
  })
  test("join commands carry the token", () => {
    const inv = { id: "i", kind: "host" as const, token: "TOK", expiresAt: new Date(), uses: 1 }
    expect(joinCommands(inv).shell).toContain("rookery host join TOK")
    expect(joinCommands(inv).curl).toContain("TOK")
    expect(meshJoinCommand({ ...inv, kind: "person" })).toContain("TOK")
  })
  test("levels", () => {
    expect(atLeast("manage", "use")).toBe(true)
    expect(atLeast("view", "use")).toBe(false)
    expect(atLeast(undefined, "view")).toBe(false)
  })
  test("problems first", () => {
    const h = (name: string, state: HostInfo["state"]) => ({ name, state }) as HostInfo
    expect(byProblems([h("a", "online"), h("b", "offline"), h("c", "pending")]).map((x) => x.name)[0]).toBe("b")
  })
  test("action arguments", () => {
    const args = [
      { name: "count", label: "Count", kind: "number" as const, required: true },
      { name: "mode", label: "Mode", kind: "choice" as const, required: false, choices: [toValue("a"), toValue("b")] },
      { name: "note", label: "Note", kind: "text" as const, required: false },
    ]
    const f = argumentFields(args)
    expect(f.map((x) => x.kind)).toEqual(["number", "enum", "text"])
    expect(f[1]?.options?.map((o) => o.value)).toEqual(["a", "b"])
    expect(argumentValues(args, { count: "3", mode: "a", note: "" })).toEqual({ count: 3, mode: "a" })
    const a = { name: "x", label: "X", arguments: [], level: "manage" as const, changes: true }
    expect(actionBlocked(a, "use")).toBeDefined()
    expect(actionBlocked(a, "manage")).toBeUndefined()
  })
})

group("value", () => {
  test("round trip", () => {
    for (const x of [null, true, 3, 1.5, "s", [1, "a"], { a: 1, b: [true] }]) expect(fromValue(toValue(x))).toEqual(x)
    expect(toValue(2).variant).toBe("int")
    expect(toValue(2.5).variant).toBe("float")
  })
})

group("rpc", () => {
  test("describe names the cause and the fix", () => {
    expect(describe(new RpcError(Code.permissionDenied, "needs manage"))).toContain("You may not")
    const pre = new RpcError(Code.failedPrecondition, "offline", { variant: "precondition", value: { fix: "start it" } })
    expect(describe(pre)).toContain("start it")
    expect(describe({ status: 12, message: "nope" })).toContain("does not offer")
  })
  test("prefixes federated facets", async () => {
    expect(prefixOf("peer/rookery.console")).toBe("peer/")
    expect(prefixOf("rookery.console")).toBe("")
    const seen: string[] = []
    const host = {
      module: { facet: "peer/rookery.console" },
      session: {
        call: async (f: string, m: string, _i: unknown, o: { timeoutMs: number }) => {
          seen.push(`${f} ${m} ${o.timeoutMs}`)
          return null
        },
      },
      facet: (n: string) => (n === "peer/rookery.hosts" ? {} : undefined),
      facets: () => [{ name: "peer/rookery.hosts" }, { name: "other/x" }],
      onSchemaChange: () => () => {},
      onConnectionChange: () => () => {},
    }
    const rpc = hostRpc(host as never)
    await rpc.call("rookery.hosts", "Hosts.get", "x")
    expect(seen).toEqual(["peer/rookery.hosts Hosts.get 20000"])
    expect(rpc.has("rookery.hosts")).toBe(true)
    expect(rpc.has("rookery.mesh")).toBe(false)
    expect(rpc.facets()).toEqual(["rookery.hosts"])
  })
  test("a missing session is unavailable", async () => {
    const rpc = hostRpc({ module: { facet: "rookery.console" }, session: undefined } as never)
    await expect(rpc.call("rookery.hosts", "Hosts.get")).rejects.toMatchObject({ code: Code.unavailable })
  })
})

group("api", () => {
  test("host facets by id", async () => {
    const fake = new FakeRpc()
    const api = new Api(fake)
    expect(api.host(HOST_ID).facet).toBe(`host.${HOST_HEX}`)
    expect(api.host(HOST_ID).reachable()).toBe(true)
    const s = await api.host(HOST_ID).status()
    expect(s.hostname).toBe("web-1")
    expect(fake.calls.at(-1)?.facet).toBe(`host.${HOST_HEX}`)
  })
  test("the hosts list follows pages", async () => {
    const fake = new FakeRpc()
    let n = 0
    fake.on("rookery.hosts", "Hosts.list", (q: { after?: Uint8Array }) => {
      n++
      return q.after ? { hosts: [{ id: "b" }] } : { hosts: [{ id: "a" }], next: new Uint8Array([1]) }
    })
    const hosts = await new Api(fake).hosts.list()
    expect(hosts.map((h) => h.id)).toEqual(["a", "b"])
    expect(n).toBe(2)
  })
})

group("terminal", () => {
  test("keys", () => {
    const k = (key: string, m: Partial<{ ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean }> = {}) =>
      dec(keyBytes({ key, ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, ...m }))
    expect(k("a")).toEqual([97])
    expect(k("Enter")).toEqual([13])
    expect(k("Backspace")).toEqual([127])
    expect(k("ArrowUp")).toEqual([27, 91, 65])
    expect(k("c", { ctrlKey: true })).toEqual([3])
    expect(k("x", { altKey: true })).toEqual([27, 120])
    expect(k("Shift")).toBeUndefined()
  })
  test("fit", () => {
    expect(fitSize(840, 408, 8.4, 17)).toEqual({ cols: 100, rows: 24 })
    expect(fitSize(1, 1, 8.4, 17).cols).toBeGreaterThan(1)
  })
  test("types in batches and reads the screen again", async () => {
    const written: number[][] = []
    let screen: Screen = { lines: [""], cursorRow: 0, cursorCol: 0, size: { cols: 80, rows: 24 }, offset: 0 }
    let changes = 0
    const m = new TerminalModel(
      "s",
      {
        screen: async () => screen,
        write: async (_s, d) => {
          written.push([...d])
          screen = { ...screen, offset: screen.offset + 1, lines: ["hi"], cursorCol: 2 }
        },
        resize: async () => null,
        get: async () => undefined,
      },
      () => changes++,
      { setTimer: () => 0, clearTimer: () => {} },
    )
    await m.poll()
    expect(m.screen?.lines).toEqual([""])
    m.type(new Uint8Array([104]))
    m.type(new Uint8Array([105]))
    await m.flush()
    expect(written).toEqual([[104, 105]])
    await m.poll()
    expect(m.screen?.lines).toEqual(["hi"])
    expect(changes).toBeGreaterThan(1)
  })
  test("a session gone ends the terminal", async () => {
    const m = new TerminalModel(
      "s",
      {
        screen: async () => {
          throw new Error("no such session")
        },
        write: async () => null,
        resize: async () => null,
        get: async () => undefined,
      },
      () => {},
      { setTimer: () => 0, clearTimer: () => {} },
    )
    await m.poll()
    expect(m.ended).toBe(true)
  })
})
