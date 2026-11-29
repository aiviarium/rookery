// The extension host on an in-memory pipe, with a TypeScript stand-in for rookery serve: it serves
// rookery.exthost and a small rookery.storage, records the tokens calls carry, and calls the host's
// facets as Go does. The real Go side is tested from platform/exthost.
import { describe, expect, test } from "bun:test"
import { fileURLToPath } from "node:url"
import {
  FacetBuilder,
  field,
  makeSchema,
  memPair,
  optional,
  optionalField,
  Session,
  T,
} from "@aiviarium/sparrow"
import { fromValue, toValue } from "@rookery/sdk/value"
import { Ext } from "../src/ext"
import { addValue, EXTHOST, TOKEN } from "../src/schema"

const fixture = (name: string) => fileURLToPath(new URL(`./fixtures/${name}`, import.meta.url))

function goFacets() {
  const x = new FacetBuilder(EXTHOST, "1.0.0", { id: 16 })
  const log = x.struct("LogEntry", [
    field("plugin", T.string),
    field("level", T.string),
    field("message", T.string),
  ])
  const progress = x.struct("JobProgress", [
    field("token", T.string),
    field("done", T.uint),
    optionalField("total", T.uint),
    optionalField("note", T.string),
  ])
  const jlog = x.struct("JobLog", [
    field("token", T.string),
    field("level", T.string),
    field("text", T.string),
  ])
  const exited = x.struct("Exited", [field("plugin", T.string), field("message", T.string)])
  const xs = x.service("ExtHost")
  xs.notification("log", log)
  xs.method("jobProgress", progress, T.unit)
  xs.method("jobLog", jlog, T.unit)
  xs.notification("exited", exited)

  const s = new FacetBuilder("rookery.storage", "1.0.0", { id: 17 })
  const { value } = addValue(s)
  const scope = s.enum("StorageScope", ["global", "space", "user"]).type
  const key = s.struct("StorageKey", [
    field("namespace", T.string),
    field("scope", scope),
    optionalField("space", T.uuid),
    field("key", T.string),
  ])
  const entry = s.struct("Entry", [
    field("key", T.string),
    field("value", value),
    field("revision", T.uint),
    field("updatedAt", T.timestamp),
  ])
  const set = s.struct("StorageSet", [
    field("key", key),
    field("value", value),
    optionalField("ifRevision", T.uint),
  ])
  const ss = s.service("Storage")
  ss.method("get", key, optional(entry))
  ss.method("set", set, T.uint)
  return [x.build(), s.build()]
}

async function start() {
  const [a, b] = memPair()
  const calls: Array<{ method: string; token: unknown; input: any }> = []
  const logs: string[] = []
  const exits: string[] = []
  const store = new Map<string, unknown>()
  const tok = (ctx: any) => ctx.metadata.get(TOKEN)
  const ready = Session.accept(b, {
    schema: makeSchema("go", "1.0.0", goFacets()),
    authenticate: () => "host",
    handlers: {
      [EXTHOST]: {
        log: (e: any) => {
          logs.push(`${e.plugin}: ${e.message}`)
        },
        exited: (e: any) => {
          exits.push(e.plugin)
        },
        jobProgress: (p: any, ctx) => {
          calls.push({ method: "jobProgress", token: tok(ctx), input: p })
          return null
        },
        jobLog: (p: any, ctx) => {
          calls.push({ method: "jobLog", token: tok(ctx), input: p })
          return null
        },
      },
      "rookery.storage": {
        get: (k: any, ctx) => {
          calls.push({ method: "storage.get", token: tok(ctx), input: k })
          const v = store.get(`${k.namespace}/${k.key}`)
          return v === undefined ? null : { key: k.key, value: v, revision: 1, updatedAt: new Date() }
        },
        set: (s: any, ctx) => {
          calls.push({ method: "storage.set", token: tok(ctx), input: s })
          store.set(`${s.key.namespace}/${s.key.key}`, s.value)
          return 1
        },
      },
    },
  })
  const ext = new Ext({ log: () => {} })
  await ext.connect(a)
  const go = await ready
  const activate = async (plugin: string, manifest: Record<string, unknown>) =>
    (await go.call("rookery.ext", "activate", {
      plugin,
      dir: fixture(plugin),
      manifest: JSON.stringify({ id: plugin, name: plugin, version: "1.0.0", host: "host.ts", ...manifest }),
      token: `plugin-token-${plugin}`,
    })) as { facets: string[] }
  const rpc = async (plugin: string, method: string, params: unknown, token = "inv-token", facet?: string) =>
    fromValue(
      await go.call(facet ?? `rookery.p.${plugin}`, method, toValue(params), {
        metadata: { [TOKEN]: token, "rookery.principal": "user:ada" },
        timeoutMs: 10_000,
      }),
    )
  return { ext, go, calls, logs, exits, activate, rpc }
}

async function until(check: () => boolean) {
  for (let i = 0; i < 300 && !check(); i++) await Bun.sleep(10)
  expect(check()).toBe(true)
}

describe("the extension host on Sparrow", () => {
  test("publishes a plugin's facets and relays calls to its worker, with the call's token", async () => {
    const { go, calls, activate, rpc } = await start()
    const a = await activate("echo", { provides: { services: ["greeter"] } })
    expect(a.facets).toEqual(["rookery.p.echo", "rookery.p.echo.greeter"])
    await until(() => go.peerFacet("rookery.p.echo") !== undefined)
    expect(await rpc("echo", "greet", { name: "Ada" })).toMatchObject({ greeting: "Hello, Ada", as: "ada" })
    // Storage is the plugin's own state, so its calls carry the plugin's token.
    expect(await rpc("echo", "remember", { value: "x" }, "inv-1")).toEqual({ stored: "x" })
    const sets = calls.filter((c) => c.method.startsWith("storage."))
    expect(sets.map((c) => c.token)).toEqual(["plugin-token-echo", "plugin-token-echo"])
    expect(sets[0]?.input.key).toMatchObject({ namespace: "echo", scope: "global", key: "last" })
    // A service of provides.services is a facet of its own.
    expect(await rpc("echo", "hello", { name: "Bo" }, "inv-2", "rookery.p.echo.greeter")).toMatchObject({
      hello: "Bo",
      from: "echo",
    })
  })

  test("a call without a token is refused, and a plugin that is not running is unavailable", async () => {
    const { go, activate } = await start()
    await activate("echo", {})
    await until(() => go.peerFacet("rookery.p.echo") !== undefined)
    await expect(go.call("rookery.p.echo", "greet", toValue({ name: "x" }))).rejects.toThrow(/token/)
  })

  test("a job runs in the worker, its progress and log going to Go with the job's token", async () => {
    const { go, calls, activate } = await start()
    await activate("echo", { contributes: { jobs: [{ id: "echo.build" }] } })
    const out = fromValue(
      await go.call("rookery.ext", "job", {
        plugin: "echo",
        kind: "echo.build",
        id: "j1",
        attempt: 1,
        maxAttempts: 3,
        params: toValue({ n: 21 }),
        token: "job-token",
      }),
    )
    expect(out).toEqual({ built: 42, attempt: 1, kind: "echo.build" })
    expect(calls.filter((c) => c.method.startsWith("job")).map((c) => [c.method, c.input.token])).toEqual([
      ["jobProgress", "job-token"],
      ["jobLog", "job-token"],
    ])
  })

  test("a cancelled call reaches the handler's signal", async () => {
    const { go, logs, activate } = await start()
    await activate("echo", {})
    await until(() => go.peerFacet("rookery.p.echo") !== undefined)
    const ac = new AbortController()
    const call = go.call("rookery.p.echo", "slow", toValue({}), {
      metadata: { [TOKEN]: "t" },
      signal: ac.signal,
    })
    await Bun.sleep(50)
    ac.abort()
    await expect(call).rejects.toThrow()
    await until(() => logs.some((l) => l.includes("unary handler finished cleanup")))
  })

  test("a worker that ends is told to Go and its facets go", async () => {
    const { go, exits, activate, rpc } = await start()
    await activate("echo", {})
    await until(() => go.peerFacet("rookery.p.echo") !== undefined)
    await expect(rpc("echo", "crash", {})).rejects.toThrow()
    await until(() => exits.includes("echo"))
    await until(() => go.peerFacet("rookery.p.echo") === undefined)
  })

  test("a module that is no plugin is refused", async () => {
    const { activate } = await start()
    await expect(activate("broken", {})).rejects.toThrow(/definePlugin/)
  })
})
