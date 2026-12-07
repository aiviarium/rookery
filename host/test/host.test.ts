// The extension host on an in-memory pipe, with a TypeScript stand-in for rookery serve: it serves
// rookery.exthost and rookery.secrets from their interfaces, records the tokens calls carry, and
// calls the host's facets as Go does. The real Go side is tested from rookery/exthost.
import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { type Facet, makeSchema, memPair, Session, SparrowError, schema } from "@aiviarium/sparrow"
import { descriptors } from "@rookery/sdk/generated"
import { fromValue, toValue } from "@rookery/sdk/value"
import { EXT, EXTHOST, Ext, PLATFORM_FACETS, TOKEN } from "../src/ext"

const fixture = (name: string) => fileURLToPath(new URL(`./fixtures/${name}`, import.meta.url))

function facetOf(b64: string, id: number): Facet {
  return { ...schema.decodeFacet(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))), id }
}

function published(name: string, id: number): Facet {
  const path = fileURLToPath(new URL(`../../interfaces/vectors/${name}@1.json`, import.meta.url))
  const v = JSON.parse(readFileSync(path, "utf8")).vectors.find(
    (x: { name: string }) => x.name === `${name}@1/facet`,
  )
  return { ...schema.decodeFacet(Uint8Array.from(Buffer.from(v.canonical_cbor, "hex"))), id }
}

async function start() {
  const [a, b] = memPair()
  const calls: Array<{ method: string; token: unknown; input: any }> = []
  const logs: string[] = []
  const exits: string[] = []
  const store = new Map<string, unknown>()
  const tok = (ctx: any) => ctx.metadata.get(TOKEN)
  const record = (method: string) => (input: any, ctx: any) => {
    calls.push({ method, token: tok(ctx), input })
    return null
  }
  const ready = Session.accept(b, {
    schema: makeSchema("go", "1.0.0", [
      facetOf(descriptors[EXTHOST].facet!, 16),
      published("rookery.secrets", 17),
    ]),
    authenticate: () => "host",
    handlers: {
      [EXTHOST]: {
        log: (e: any) => {
          logs.push(`${e.plugin}: ${e.message}`)
        },
        exited: (e: any) => {
          exits.push(e.plugin)
        },
        jobProgress: record("jobProgress"),
        jobStep: record("jobStep"),
        jobLog: record("jobLog"),
        handle: record("handle"),
        unhandle: record("unhandle"),
      },
      "rookery.secrets": {
        get: (k: any, ctx) => {
          calls.push({ method: "secrets.get", token: tok(ctx), input: k })
          const v = store.get(`${k.namespace}/${k.name}`)
          if (v === undefined) throw new SparrowError("not_found", `no secret ${k.name}`)
          return v
        },
        set: (s: any, ctx) => {
          calls.push({ method: "secrets.set", token: tok(ctx), input: s })
          store.set(`${s.key.namespace}/${s.key.name}`, s.value)
          return null
        },
      },
    },
  })
  const ext = new Ext({ log: () => {} })
  await ext.connect(a)
  const go = await ready
  const activate = async (plugin: string, manifest: Record<string, unknown> = {}) =>
    (await go.call(EXT, "activate", {
      plugin,
      dir: fixture(plugin),
      manifest: JSON.stringify({
        id: plugin,
        name: plugin,
        version: "1.0.0",
        entry: { definition: "plugin.ts", server: "host.ts" },
        ...manifest,
      }),
      token: `plugin-token-${plugin}`,
    })) as { facets: string[] }
  const call = (
    facet: string,
    method: string,
    input: unknown,
    token = "inv-token",
    more: Record<string, string> = {},
  ) =>
    go.call(facet, method, input, {
      metadata: { [TOKEN]: token, "rookery.principal": "user:ada", ...more },
      timeoutMs: 10_000,
    })
  return { ext, go, calls, logs, exits, store, activate, call }
}

async function until(check: () => boolean) {
  for (let i = 0; i < 300 && !check(); i++) await Bun.sleep(10)
  expect(check()).toBe(true)
}

describe("the extension host on Sparrow", () => {
  test("rookery.ext is the interface's facet", async () => {
    const { go } = await start()
    const f = go.peerFacet(EXT)!
    expect(Buffer.from(f.implements!).toString("hex")).toBe(descriptors[EXT].hash)
  })

  test("publishes a plugin's typed facets and relays calls to its worker, with the call's token", async () => {
    const { go, calls, activate, call } = await start()
    const a = await activate("echo")
    expect(a.facets).toEqual(["rookery.p.echo", "rookery.p.echo.greeter"])
    const f = go.peerFacet("rookery.p.echo")!
    expect(f.services.map((s) => s.name)).toEqual(["Echo"])
    const reset = f.services[0]!.methods.find((m) => m.name === "reset")!
    expect(reset.annotations["sparrow.level"]).toBe("manage")
    expect(await call("rookery.p.echo", "greet", { name: "Ada" })).toEqual({
      greeting: "Hello, Ada",
      as: "ada",
      from: "echo",
    })
    // Calls through rk act as the plugin, so they carry the plugin's token.
    expect(await call("rookery.p.echo", "remember", { value: "x1" }, "inv-1")).toEqual({ stored: "x1" })
    const sets = calls.filter((c) => c.method.startsWith("secrets."))
    expect(sets.map((c) => c.token)).toEqual(["plugin-token-echo", "plugin-token-echo"])
    expect(sets[0]?.input.key).toMatchObject({ namespace: "echo", scope: "global", name: "last" })
    // The space Go passes on is the call's ctx.space.
    const space = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
    expect(await call("rookery.p.echo", "where", null, "inv-2", { "rookery.space": space })).toEqual({
      space,
    })
    expect(await call("rookery.p.echo", "where", null)).toEqual({})
    // A facet of its own name.
    expect(await call("rookery.p.echo.greeter", "hello", {})).toEqual({ hello: "you", from: "echo" })
    // Its job kind was registered with the plugin's token before it answered.
    expect(calls.filter((c) => c.method === "handle")).toEqual([
      { method: "handle", token: "plugin-token-echo", input: { kind: "echo.build" } },
    ])
  })

  test("a stream's items reach the caller", async () => {
    const { go, activate } = await start()
    await activate("echo")
    const items: unknown[] = []
    for await (const n of go.stream("rookery.p.echo", "count", { to: 3 }, { metadata: { [TOKEN]: "t" } }))
      items.push(Number(n))
    expect(items).toEqual([1, 2, 3])
  })

  test("a handler's error keeps its status and typed detail", async () => {
    const { activate, call } = await start()
    await activate("echo")
    const e = (await call("rookery.p.echo", "fail", null).catch((x) => x)) as SparrowError
    expect(e).toBeInstanceOf(SparrowError)
    expect(e.code).toBe("not_found")
    expect(e.details).toMatchObject({
      type: 82,
      value: { variant: "missing", value: { kind: "thing", id: "x" } },
    })
  })

  test("a call without a token is refused", async () => {
    const { go, activate } = await start()
    await activate("echo")
    await expect(go.call("rookery.p.echo", "greet", { name: "x" })).rejects.toThrow(/token/)
  })

  test("a job runs in the worker, its progress and log going to Go with the job's token", async () => {
    const { go, calls, activate } = await start()
    await activate("echo")
    const out = fromValue(
      await go.call(EXT, "job", {
        plugin: "echo",
        kind: "echo.build",
        id: "0190a7c8-0000-7000-8000-000000000001",
        attempt: 1,
        maxAttempts: 3,
        params: { n: toValue(21) },
        token: "job-token",
      }),
    )
    expect(out).toEqual({ built: 42, attempt: 1, kind: "echo.build" })
    expect(calls.filter((c) => c.method.startsWith("job")).map((c) => [c.method, c.token, c.input])).toEqual([
      ["jobProgress", "job-token", { done: 1, total: 2, note: "halfway" }],
      ["jobStep", "job-token", { id: "build", ordinal: 0, name: "Build", state: "running" }],
      ["jobLog", "job-token", { level: "info", text: "building 21" }],
      ["jobStep", "job-token", { id: "build", ordinal: 0, name: "Build", state: "succeeded" }],
    ])
  })

  test("a cancelled call reaches the handler's signal", async () => {
    const { go, logs, activate } = await start()
    await activate("echo")
    const ac = new AbortController()
    const c = go.call("rookery.p.echo", "slow", null, { metadata: { [TOKEN]: "t" }, signal: ac.signal })
    await Bun.sleep(50)
    ac.abort()
    await expect(c).rejects.toThrow()
    await until(() => logs.some((l) => l.includes("unary handler finished cleanup")))
  })

  test("deactivating runs the plugin's cleanup", async () => {
    const { go, store, activate } = await start()
    await activate("echo")
    await go.call(EXT, "deactivate", "echo")
    expect(new TextDecoder().decode(store.get("echo/disposed") as Uint8Array)).toBe("yes")
    expect(go.peerFacet("rookery.p.echo")).toBeUndefined()
  })

  test("a worker that ends is told to Go and its facets go", async () => {
    const { go, exits, activate, call } = await start()
    await activate("echo")
    await expect(call("rookery.p.echo", "crash", null)).rejects.toThrow()
    await until(() => exits.includes("echo"))
    await until(() => go.peerFacet("rookery.p.echo") === undefined)
  })

  test("third-party server halves get their own processes", async () => {
    const { go, activate, call } = await start()
    await activate("echo")
    await activate("other")
    const one = (await call("rookery.p.echo", "pid", null)) as { pid: number }
    const two = (await call("rookery.p.other", "pid", null)) as { pid: number }
    expect(one.pid).not.toBe(two.pid)
    await expect(call("rookery.p.other", "crash", null)).rejects.toThrow()
    await until(() => go.peerFacet("rookery.p.other") === undefined)
    expect((await call("rookery.p.echo", "pid", null)) as { pid: number }).toEqual(one)
    // The plugin's process keeps none of the host's environment: its PATH,
    // a HOME in its own folder, and its id.
    const env = (await call("rookery.p.echo", "env", null)) as { names: string[]; home: string }
    expect(env.names).toEqual(["HOME", "PATH", "ROOKERY_PLUGIN"])
    expect(env.home).toBe(fixture("echo"))
  })

  test("the platform allow-list leaves the doctable out", () => {
    expect(PLATFORM_FACETS.has("rookery.secrets")).toBe(true)
    expect(PLATFORM_FACETS.has("rookery.doctable")).toBe(false)
  })

  test("a module that is no plugin is refused", async () => {
    const { activate } = await start()
    await expect(activate("broken")).rejects.toThrow(/defineServer/)
  })
})
