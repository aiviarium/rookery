import { expect, describe as group, test } from "bun:test"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { schema } from "@aiviarium/sparrow"
import { grouped, problemsAt } from "@aiviarium/sparrow-client/ui"
import { flush } from "solid-js"
import type { HostInfo, Setting, SettingScope, Space } from "../src/api"
import { Api } from "../src/api"
import { avatarProblem } from "../src/avatar"
import {
  actionBlocked,
  ago,
  atLeast,
  byProblems,
  bytes,
  cleanPath,
  joinCommands,
  labelsText,
  meshJoinCommand,
  PERMISSIONS,
  parentPath,
  parseLabels,
  parsePrincipal,
  pathSteps,
  permissionText,
  principalLabel,
  rootOf,
  validHostName,
} from "../src/format"
import { descriptors } from "../src/generated"
import { newHostName } from "../src/names"
import { type Call, Code, describe, hostRpc, prefixOf, RpcError } from "../src/rpc"
import { decodeFacet, formOf, parseSize, startValues, structValue } from "../src/schema"
import { CONTROL, CONTROL_KIND, INPUT, OUTPUT, sessionStream, sizePayload } from "../src/terminal"
import { fromValue, toValue } from "../src/value"
import { featureDraft } from "../src/views/features"
import { hubName } from "../src/views/hubname"
import { methodsOf } from "../src/views/methods"
import { spaceResource, spaceTree } from "../src/views/projects"
import { fieldOf, layerChoices, layerName, spaceChain, winner } from "../src/views/settings"
import { facetBytes, facetOf, incusServer } from "./facets"
import { FakeRpc, HOST_HEX, HOST_ID } from "./fake"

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
    expect(principalLabel("peer:otherhub/user:g1")).toBe("g1 · otherhub")
    expect(principalLabel("peer:otherhub/node:n")).toContain("peer")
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
  test("generated host names", () => {
    const n = newHostName()
    expect(n).toMatch(/^[a-z]+-[a-z]+$/)
    expect(validHostName(n)).toBe(true)
    // A clash is tried again, and a name that keeps clashing gets a number.
    let i = 0
    const seq = [0, 0, 0.5, 0.5]
    expect(newHostName(["amber-badger"], () => seq[i++ % seq.length]!)).not.toBe("amber-badger")
    expect(newHostName(["amber-badger"], () => 0)).toBe("amber-badger-2")
  })
  test("recommended features follow the host type", () => {
    const f = (feature: string, types: string[], recommended: string[], requires: string[] = []) => ({
      feature,
      plugin: feature.split("/")[0]!,
      label: feature,
      facet: new Uint8Array(),
      types,
      requires,
      offers: [],
      recommended,
    })
    const catalogue = {
      types: [],
      role: new Uint8Array(),
      features: [
        f("incus/server", ["nest"], ["nest"]),
        f("host/cockpit", ["nest", "workstation"], []),
        f("ws/desktop", ["workstation"], ["workstation"]),
        f("ws/tools", ["workstation"], ["workstation"], ["ws/base"]),
        f("ws/base", ["workstation"], []),
      ],
    } as never
    const d = featureDraft(catalogue)
    const on = () => d.uses().map((u) => u.feature)
    d.recommend("nest")
    expect(on()).toEqual(["incus/server"])
    d.recommend("workstation")
    expect(on()).toEqual(["ws/desktop", "ws/base", "ws/tools"])
    // Switched off by hand, it stays off until the type changes again. One switched on by hand stays.
    flush()
    d.remove(d.entries().find((e) => e.feature === "ws/desktop")!.key)
    d.add("host/cockpit")
    d.recommend("nest")
    expect(on()).toEqual(["host/cockpit", "incus/server"])
    // A profile loaded with features keeps them: nothing is switched off that recommend did not switch on.
    const saved = featureDraft(catalogue, [{ feature: "ws/base", config: {} }])
    saved.recommend("nest")
    expect(saved.uses().map((u) => u.feature)).toEqual(["ws/base", "incus/server"])
  })
  test("paths", () => {
    expect(parentPath("/srv/a/b")).toBe("/srv/a")
    expect(parentPath("/srv")).toBe("/")
    expect(cleanPath(" /srv//a/./b/../c/ ")).toBe("/srv/a/c")
    expect(cleanPath("/..")).toBe("/")
    expect(cleanPath("srv")).toBeUndefined()
    expect(pathSteps("/srv/a")).toEqual([
      { name: "/", path: "/" },
      { name: "srv", path: "/srv" },
      { name: "a", path: "/srv/a" },
    ])
    const roots = [{ path: "/" }, { path: "/home/agent" }, { path: "/home/agentx" }]
    expect(rootOf(roots, "/home/agent/x")?.path).toBe("/home/agent")
    expect(rootOf(roots, "/home/agentx")?.path).toBe("/home/agentx")
    expect(rootOf(roots, "/etc")?.path).toBe("/")
    expect(rootOf([{ path: "/srv" }], "/etc")).toBeUndefined()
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
  test("actions blocked by level", () => {
    const a = { level: "manage" as const }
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
    const h = fake.w.hosts[0]!
    fake.on("rookery.hosts", "Hosts.list", (q) => {
      n++
      return q.after ? { hosts: [{ ...h, id: "b" }] } : { hosts: [{ ...h, id: "a" }], next: new Uint8Array([1]) }
    })
    const hosts = await new Api(fake).hosts.list()
    expect(hosts.map((h) => h.id)).toEqual(["a", "b"])
    expect(n).toBe(2)
  })
})

group("terminal", () => {
  test("an attach as the terminal's stream: output, typing, and control frames", async () => {
    const sent: [number, number[]][] = []
    let push: (b: Uint8Array) => void = () => {}
    let finish: () => void = () => {}
    const call = {
      // As the real client: an output with a byte token has no result until the call ends.
      result: () => new Promise(() => {}),
      async *byteChunks(token: number) {
        if (token !== OUTPUT) return
        const q: Uint8Array[] = []
        let wake: (() => void) | undefined
        let done = false
        push = (b) => {
          q.push(b)
          wake?.()
        }
        finish = () => {
          done = true
          wake?.()
        }
        for (;;) {
          while (q.length) yield q.shift()!
          if (done) return
          await new Promise<void>((ok) => (wake = ok))
        }
      },
      sendBytes: async (token: number, data: Uint8Array) => void sent.push([token, [...data]]),
      cancel() {},
      bytes: async () => new Uint8Array(),
      [Symbol.asyncIterator]: async function* () {},
    } as unknown as Call
    const s = sessionStream(call)
    await new Promise((ok) => setTimeout(ok, 0))
    push(new Uint8Array([104]))
    await new Promise((ok) => setTimeout(ok, 0))
    const got: number[] = []
    s.onData((b) => got.push(...b))
    expect(got).toEqual([104])
    s.input(new Uint8Array([97]), false)
    s.input(new Uint8Array([27]), true)
    s.resize(100, 30)
    s.resize(100, 30)
    s.focus(true)
    let closed = false
    s.onClose?.(() => (closed = true))
    finish()
    await new Promise((ok) => setTimeout(ok, 0))
    expect(closed).toBe(true)
    expect(sent).toEqual([
      [INPUT, [97]],
      [CONTROL, [CONTROL_KIND.reply, 1, 0, 27]],
      [CONTROL, [CONTROL_KIND.resize, 4, 0, ...sizePayload(100, 30)]],
      [CONTROL, [CONTROL_KIND.focus, 1, 0, 1]],
    ])
  })
  test("a host that never reads control frames still gets typing and Sessions.resize", async () => {
    const sizes: string[] = []
    const typed: number[][] = []
    const call = {
      result: () => new Promise(() => {}),
      sendBytes: (token: number, b: Uint8Array) => {
        if (token === CONTROL) return new Promise(() => {})
        typed.push([...b])
        return Promise.resolve()
      },
      byteChunks: async function* () {},
    } as unknown as Call
    const s = sessionStream(call, { resize: (c, r) => sizes.push(`${c}x${r}`) })
    s.resize(80, 24)
    s.input(new Uint8Array([104, 105]), false)
    await new Promise((r) => setTimeout(r, 0))
    expect(sizes).toEqual(["80x24"])
    expect(typed).toEqual([[104, 105]])
  })
})

group("schema forms", () => {
  test("fields from rookery.ui annotations", () => {
    const f = formOf(decodeFacet(facetBytes(incusServer)), "Config")
    expect(f.fields.map((x) => [x.key, x.kind, x.title, x.required ?? false])).toEqual([
      ["driver", "enum", "Storage driver", true],
      ["pool_size", "number", "Pool size", true],
      ["token", "secret", "Cluster token", false],
    ])
    expect(f.fields[0]?.options?.map((o) => o.value)).toEqual(["dir", "btrfs"])
    expect(f.fields[1]?.help).toBe("In GB.")
    expect(f.fields[2]?.group).toBe("Cluster")
    expect(f.defaults).toEqual({ driver: "dir", pool_size: 20 })
    expect(grouped(f.fields).map((g) => [g.group, g.fields.length])).toEqual([
      [undefined, 2],
      ["Cluster", 1],
    ])
  })
  test("values: defaults under what is set, blanks left out", () => {
    const f = formOf(incusServer, "Config")
    expect(startValues(f, { pool_size: 30 })).toEqual({ driver: "dir", pool_size: 30 })
    expect(structValue(f, { driver: "btrfs", pool_size: 30, token: "" })).toEqual({ driver: "btrfs", pool_size: 30 })
  })
  test("a number or size kept as text: the form holds numbers, the value sent is text", () => {
    const f = formOf(
      facetOf("p", {
        Args: [
          {
            name: "cpus",
            type: schema.T.string,
            optional: true,
            ann: { "rookery.ui.kind": "number", "rookery.ui.default": "2" },
          },
          {
            name: "memory",
            type: schema.T.string,
            optional: true,
            ann: { "rookery.ui.kind": "bytes", "rookery.ui.default": "4GiB" },
          },
        ],
      }),
      "Args",
    )
    expect(f.fields.map((x) => [x.key, x.kind, x.asText])).toEqual([
      ["cpus", "number", true],
      ["memory", "bytes", true],
    ])
    expect(f.defaults).toEqual({ cpus: 2, memory: 4 * 2 ** 30 })
    expect(startValues(f, { memory: "512MiB" })).toEqual({ cpus: 2, memory: 512 * 2 ** 20 })
    expect(structValue(f, { cpus: 4, memory: 2 ** 30 })).toEqual({ cpus: "4", memory: "1073741824" })
    expect(parseSize("1.5g")).toBe(1.5 * 2 ** 30)
    expect(parseSize("lots")).toBeUndefined()
  })
  test("problems by field", () => {
    const p = problemsAt(
      [
        { path: ["features", "0", "config", "pool_size"], message: "too small" },
        { path: ["features", "1", "config", "x"], message: "other feature" },
        { path: ["features", "0", "config"], message: "whole" },
      ],
      ["features", "0", "config"],
    )
    expect(p.byField).toEqual({ pool_size: "too small" })
  })
  test("a facet's methods", () => {
    const m = methodsOf(incusServer)
    expect(m.map((x) => [x.name, x.label, x.level, x.output, x.unit])).toEqual([
      ["Actions.restore", "Restore a snapshot", "manage", "items", false],
      ["Actions.status", "Status", "use", "value", true],
      ["Actions.ids", "Snapshot ids", "use", "items", true],
    ])
    expect(m[0]?.form?.fields[0]?.choicesFrom).toBe("ids")
    expect(m[0]?.form?.defaults).toEqual({ snapshot: "latest" })
  })
})

group("the fake", () => {
  // The fake stands in for Rookery's facets, so it must not drift from interfaces/: every facet it offers is
  // an interface's, and every method it answers is one of that interface's.
  const ifaceOf = (facet: string) => (facet === "host" || facet.startsWith("host.") ? "rookery.host" : facet)
  test("offers only facets of interfaces", () => {
    // A feature's or a provisioner's facet implements rookery.feature or rookery.provisioner under its own name.
    for (const f of new FakeRpc().facetNames.filter((n) => !/^host\.[0-9a-f]+\.(f|prov)\./.test(n)))
      expect(Object.keys(descriptors)).toContain(ifaceOf(f))
  })
  test("answers only methods of the interfaces", () => {
    const fake = new FakeRpc()
    const wrong: string[] = []
    for (const key of fake.handlers.keys()) {
      const [facet, method] = key.split(" ") as [string, string]
      const d = descriptors[ifaceOf(facet) as keyof typeof descriptors]
      if (!d?.methods[method]) wrong.push(key)
    }
    // The streams it answers in open().
    expect(descriptors["rookery.hosts"].methods["Hosts.watch"]).toBeDefined()
    expect(descriptors["rookery.jobs"].methods["Jobs.watch"]).toBeDefined()
    expect(descriptors["rookery.host"].methods["Sessions.attach"]).toBeDefined()
    expect(wrong).toEqual([])
  })
})

group("permissions", () => {
  test("the plain words are platform/api/plugindef's", () => {
    const go = readFileSync(join(import.meta.dir, "..", "..", "platform", "api", "plugindef", "manifest.go"), "utf8")
    const block = go.slice(go.indexOf("var Permissions = map[string]string{"))
    const want: Record<string, string> = {}
    for (const m of block.slice(0, block.indexOf("\n}")).matchAll(/"([^"]+)":\s*"([^"]+)"/g)) want[m[1]!] = m[2]!
    expect(Object.keys(want).length).toBeGreaterThan(5)
    expect(PERMISSIONS).toEqual(want)
    expect(permissionText("machines:apply")).toContain("as root")
  })
})

group("hub name", () => {
  const ctx = (saved: string, calls: unknown[]) =>
    ({
      api: {
        has: () => true,
        settings: {
          get: async () => ({
            namespace: "rookery",
            key: "rookery.name",
            value: saved ? { variant: "text", value: saved } : undefined,
          }),
          set: async (...a: unknown[]) => void calls.push(["set", ...a]),
          reset: async (...a: unknown[]) => void calls.push(["reset", ...a]),
        },
      },
      ui: { prompt: async () => "  Cloud  ", toast: () => {} },
      ns: "rookery.console",
    }) as never

  test("gives the saved name to the hub and saves a new one", async () => {
    const names: string[] = []
    const calls: unknown[] = []
    const n = hubName(ctx("Home", calls), (x) => names.push(x))
    await Promise.resolve()
    await Promise.resolve()
    expect(names).toEqual(["Home"])
    await n.rename()
    expect(names).toEqual(["Home", "Cloud"])
    expect(calls).toEqual([["set", "rookery", "rookery.name", { variant: "text", value: "Cloud" }]])
  })

  test("behind a peer prefix saves the name without naming the hub it runs in", async () => {
    const calls: unknown[] = []
    await hubName(ctx("Home", calls), undefined).rename()
    expect(calls).toEqual([["set", "rookery", "rookery.name", { variant: "text", value: "Cloud" }]])
  })
})

group("scoped settings", () => {
  const sp = (id: string, name: string, parent?: string) =>
    ({
      id,
      name,
      parent,
      slug: id,
      kind: "project",
      owner: "user:a",
      personal: false,
      createdAt: new Date(),
      level: "manage",
    }) as Space
  const spaces = [sp("t", "Team"), sp("p", "Project", "t"), sp("s", "Sub", "p"), sp("o", "Other")]

  test("a space's chain runs from the outermost in", () => {
    expect(spaceChain(spaces, "s").map((s) => s.id)).toEqual(["t", "p", "s"])
    expect(spaceChain(spaces, "nope")).toEqual([])
  })
  test("the picker lists the most personal layer first", () => {
    const c = layerChoices({ space: "s", host: "h" }, spaceChain(spaces, "s"), "web-1")
    expect(c.map((x) => x.label)).toEqual(["You in Sub", "You", "Sub", "Project", "Team", "web-1", "Server"])
    expect(layerChoices({}, []).map((x) => x.scope)).toEqual(["user", "global"])
  })
  test("a value comes from the last layer set, unless a lock before it holds", () => {
    const l = (scope: SettingScope, set: boolean, locked = false, space?: string) => ({ scope, set, locked, space })
    const s = (layers: ReturnType<typeof l>[]) => ({ namespace: "n", key: "n.k", layers }) as Setting
    expect(winner(s([l("global", true), l("space", true, false, "p"), l("user", true)]))?.scope).toBe("user")
    expect(winner(s([l("global", true), l("space", true, true, "p"), l("user", true)]))?.space).toBe("p")
    expect(winner(s([l("global", false), l("user", false)]))).toBeUndefined()
    // The server's config fixes a value over every layer, and names itself.
    const fixed = winner(s([l("fixed", true, true), l("global", true), l("user", true)]))
    expect(fixed?.scope).toBe("fixed")
    expect(layerName(fixed!, [])).toBe("the server's config")
    expect(winner(s([l("deployment", true), l("user", false)]))?.scope).toBe("deployment")
  })
  test("each type gets its control", () => {
    const of = (type: string, choices: string[] = []) =>
      fieldOf({ namespace: "n", key: "n.k", declaration: { title: "K", type, choices, scopes: [] } } as Setting)
    expect(of("integer")).toMatchObject({ kind: "number", step: 1 })
    expect(of("enum", ["a", "b"]).options).toHaveLength(2)
    expect(of("text").kind).toBe("longtext")
    expect(of("secret").kind).toBe("secret")
  })
  test("spaces in tree order, with their depth", () => {
    expect(spaceTree(spaces).map((r) => `${r.depth}${r.space.id}`)).toEqual(["0o", "0t", "1p", "2s"])
    expect(spaceResource("0190-ab")).toBe("space://0190ab")
  })
})

test("avatarProblem allows the picture types the server takes, up to 1 MiB", () => {
  expect(avatarProblem({ type: "image/png", size: 1000 })).toBeUndefined()
  expect(avatarProblem({ type: "IMAGE/JPEG", size: 1 << 20 })).toBeUndefined()
  expect(avatarProblem({ type: "image/svg+xml", size: 10 })).toBeDefined()
  expect(avatarProblem({ type: "image/webp", size: (1 << 20) + 1 })).toBeDefined()
})
