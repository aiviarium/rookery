import { describe, expect, test } from "bun:test"
import { SparrowError, schema } from "@aiviarium/sparrow"
import {
  action,
  definePlugin,
  defineServer,
  disposable,
  feature,
  packages,
  RookeryError,
  results,
  t,
} from "@rookery/sdk"
import { platformParts, toDefinition } from "@rookery/sdk/plugin"
import { makeApi } from "../src/api"
import { compileFacet, fromWire, toWire } from "../src/facet"
import { HostRuntime, type HostTransport } from "../src/host/runtime"
import { toValue } from "../src/value"

describe("errors", () => {
  test("a SparrowError keeps its status and its ErrorDetail", () => {
    const detail = { variant: "missing" as const, value: { kind: "row", id: "r1" } }
    const e = RookeryError.from(
      new SparrowError("not_found", "no row r1", { type: 82, typeName: "ErrorDetail", value: detail }),
    )
    expect(e.code).toBe("not_found")
    expect(e.message).toBe("no row r1")
    expect(e.detail).toEqual(detail)
    expect(e.toBody()).toEqual({ code: "not_found", message: "no row r1", detail })
  })

  test("anything else is internal, and an abort is cancelled", () => {
    expect(RookeryError.from(new Error("boom")).code).toBe("internal")
    expect(RookeryError.from(new DOMException("x", "AbortError")).code).toBe("cancelled")
    const same = new RookeryError("aborted", "rev 3")
    expect(RookeryError.from(same)).toBe(same)
  })

  test("disposable runs its cleanup once", () => {
    let n = 0
    const d = disposable(() => n++)
    d.dispose()
    d.dispose()
    expect(n).toBe(1)
  })
})

describe("facets", () => {
  const greet = {
    name: "greet",
    input: t.struct({ name: t.string, mood: t.optional(t.enum(["glad", "calm"])) }).desc,
    output: t.struct({ greeting: t.string, extra: t.value }).desc,
    stream: false,
    level: "use" as const,
  }

  test("compile to a valid facet with the core Value and ErrorDetail and the plugin's types from 128", () => {
    const f = compileFacet("rookery.p.demo", "1.0.0", "Demo", [
      greet,
      {
        name: "wipe",
        input: t.unit.desc,
        output: t.bool.desc,
        stream: false,
        level: "manage",
        doc: "Wipes.",
      },
      { name: "count", input: t.uint.desc, output: t.uint.desc, stream: true, level: "use" },
    ])
    schema.validateFacet({ ...f, id: 16 })
    const names = new Map(f.types.map((x) => [x.name, x.id]))
    expect(names.get("Value")).toBe(79)
    expect(names.get("ValueMap")).toBe(80)
    expect(names.get("ErrorDetail")).toBe(82)
    expect(names.get("GreetInput")).toBeGreaterThanOrEqual(128)
    expect(names.has("GreetInputMood")).toBe(true)
    const input = f.types.find((x) => x.name === "GreetInput") as schema.StructDef
    expect(input.fields.map((x) => [x.name, x.flags])).toEqual([
      ["name", 0],
      ["mood", schema.FieldFlags.optional],
    ])
    const ms = f.services[0]!.methods
    expect(ms.find((m) => m.name === "wipe")!.annotations).toEqual({
      "sparrow.level": "manage",
      doc: "Wipes.",
    })
    const count = ms.find((m) => m.name === "count")!
    expect(schema.isStream(count.output)).toBe(true)
    expect(count.flags & schema.MethodFlags.outputEnds).toBeTruthy()
  })

  test("two types of one name are refused", () => {
    const a = t.struct({ x: t.int }, { name: "Thing" }).desc
    const b = t.struct({ y: t.int }, { name: "Thing" }).desc
    expect(() =>
      compileFacet("rookery.p.demo", "1.0.0", "Demo", [
        { name: "m", input: a, output: b, stream: false, level: "use" },
      ]),
    ).toThrow(/two types are named Thing/)
  })

  test("values convert between plain JavaScript and the codec's Value", () => {
    const d = greet.output
    const wire = toWire(d, { greeting: "hi", extra: { n: 1, at: [true] } })
    expect(wire).toEqual({ greeting: "hi", extra: toValue({ n: 1, at: [true] }) })
    expect(fromWire(d, wire)).toEqual({ greeting: "hi", extra: { n: 1, at: [true] } })
    expect(fromWire(t.uint.desc, 5n)).toBe(5)
    expect(toWire(greet.input, { name: "a", mood: undefined })).toEqual({ name: "a" })
  })

  test("t.removed keeps field tags as tombstones across compatible upgrades", () => {
    const v1Cfg = t.struct({
      legacy: t.optional(t.string),
      keep: t.optional(t.bool),
    })
    const v2Cfg = t.struct({
      legacy: t.removed(t.optional(t.string)),
      keep: t.optional(t.bool),
      added: t.optional(t.string),
    })
    const f1 = schema.decodeFacet(
      toDefinition(
        "demo",
        "1.0.0",
        definePlugin({ features: [feature("thing", { label: "Thing", config: v1Cfg })] }),
        { migrate: false },
      ).features[0]!.facet,
    )
    const f2 = schema.decodeFacet(
      toDefinition(
        "demo",
        "1.1.0",
        definePlugin({ features: [feature("thing", { label: "Thing", config: v2Cfg })] }),
        { migrate: false },
      ).features[0]!.facet,
    )
    schema.checkCompatible({ ...f1, id: 16 }, { ...f2, id: 16 })
    const cfg = f2.types.find((x) => x.name === "Config") as schema.StructDef
    expect(cfg.fields.map((x) => [x.tag, x.name, x.flags])).toEqual([
      [0, "legacy", schema.FieldFlags.optional | schema.FieldFlags.removed],
      [1, "keep", schema.FieldFlags.optional],
      [2, "added", schema.FieldFlags.optional],
    ])
    expect(toWire(v2Cfg.desc, { keep: true, added: "ok" })).toEqual({ keep: true, added: "ok" })
    expect(fromWire(v2Cfg.desc, { legacy: "ignored", keep: true })).toEqual({ keep: true })
  })

  test("t.removed works in unions with FieldFlags.removed only and fails outside fields/variants", () => {
    const u1 = t.union({ gone: t.string, live: t.int }, { name: "Choice" })
    const u2 = t.union({ gone: t.removed(t.string), live: t.int, extra: t.bool }, { name: "Choice" })
    const f1 = compileFacet("rookery.p.demo", "1.0.0", "Demo", [
      { name: "pick", input: u1.desc, output: t.unit.desc, stream: false, level: "use" },
    ])
    const f2 = compileFacet("rookery.p.demo", "1.1.0", "Demo", [
      { name: "pick", input: u2.desc, output: t.unit.desc, stream: false, level: "use" },
    ])
    schema.checkCompatible({ ...f1, id: 16 }, { ...f2, id: 16 })
    const choice = f2.types.find((x) => x.name === "Choice") as schema.UnionDef
    expect(choice.variants.map((v) => [v.tag, v.name, v.flags])).toEqual([
      [0, "gone", schema.FieldFlags.removed],
      [1, "live", 0],
      [2, "extra", 0],
    ])
    expect(choice.variants[0]!.flags & schema.FieldFlags.optional).toBe(0)
    expect(toWire(u2.desc, { variant: "live", value: 42 })).toEqual({ variant: "live", value: 42 })
    expect(() => toWire(u2.desc, { variant: "gone", value: "x" } as never)).toThrow(/no variant gone/)
    expect(fromWire(u2.desc, { variant: "gone", value: "x" })).toEqual({ variant: "gone", value: "x" })

    for (const bad of [
      t.list(t.removed(t.string)).desc,
      t.map(t.removed(t.string)).desc,
      t.optional(t.removed(t.string)).desc,
      t.struct({ a: t.removed(t.removed(t.string)) }).desc,
      t.removed(t.string).desc,
    ]) {
      expect(() =>
        compileFacet("rookery.p.demo", "1.0.0", "Demo", [
          { name: "bad", input: bad, output: t.unit.desc, stream: false, level: "use" },
        ]),
      ).toThrow(/t\.removed/)
    }
    expect(() =>
      compileFacet("rookery.p.demo", "1.0.0", "Demo", [
        { name: "bad", input: t.unit.desc, output: t.removed(t.string).desc, stream: false, level: "use" },
      ]),
    ).toThrow(/t\.removed/)
  })
})

describe("action results and roles", () => {
  const facetOf = (actions: Record<string, ReturnType<typeof action>>) => {
    const def = toDefinition(
      "demo",
      "1.0.0",
      definePlugin({ features: [feature("thing", { label: "Thing", actions })] }),
      { migrate: false },
    )
    return schema.decodeFacet(def.features[0]!.facet)
  }

  test("a result is a unary method of its kind's type, with its annotations", () => {
    const f = facetOf({
      status: action({ label: "Status", role: "status", result: "status" }),
      list: action({ label: "List", result: "table" }),
      site: action({ label: "Site", result: "link" }),
    })
    const methods = new Map(f.services[0]!.methods.map((m) => [m.name, m]))
    for (const [name, type, kind] of [
      ["status", "StatusResult", "status"],
      ["list", "TableResult", "table"],
      ["site", "LinkResult", "link"],
    ] as const) {
      const m = methods.get(name)!
      expect(schema.isStream(m.output)).toBe(false)
      const td = f.types.find((x) => x.id === m.output)!
      expect(td.name).toBe(type)
      expect(m.annotations["rookery.ui.result"]).toBe(kind)
    }
    expect(methods.get("status")!.annotations["rookery.role"]).toBe("status")
    expect(results.status.desc.kind).toBe("struct")
  })

  test("a hidden action is annotated and callable", () => {
    const f = facetOf({ ids: action({ label: "Ids", hidden: true }) })
    const m = f.services[0]!.methods[0]!
    expect(m.annotations["rookery.ui.hidden"]).toBe(true)
    expect(schema.isStream(m.output)).toBe(true)
  })

  test("a job is annotated and refused with a terminal or a result", () => {
    const f = facetOf({ backup: action({ label: "Back up", job: true }) })
    expect(f.services[0]!.methods[0]!.annotations["rookery.job"]).toBe(true)
    expect(() => facetOf({ t: action({ label: "T", job: true, terminal: true }) })).toThrow(/a job cannot/)
    expect(() => facetOf({ t: action({ label: "T", job: true, result: "status" }) })).toThrow(/a job cannot/)
  })

  test("a result with a terminal, two actions of a role, and a status role without a status result are refused", () => {
    expect(() => facetOf({ t: action({ label: "T", result: "status", terminal: true }) })).toThrow(
      /a result and a terminal/,
    )
    expect(() =>
      facetOf({
        a: action({ label: "A", role: "status", result: "status" }),
        b: action({ label: "B", role: "status", result: "status" }),
      }),
    ).toThrow(/both have the role status/)
    expect(() => facetOf({ a: action({ label: "A", role: "status" }) })).toThrow(/needs the status result/)
    expect(() => facetOf({ a: action({ label: "A", role: "account", result: "table" }) })).toThrow(
      /needs the status result/,
    )
  })
})

describe("the platform's API", () => {
  test("calls a method by its name alone, a stream as an iterable", async () => {
    const seen: unknown[] = []
    const api = makeApi({
      unary: async (facet, method, input) => {
        seen.push([facet, method, input])
        return null
      },
      stream: async function* (facet, method) {
        seen.push([facet, method])
        yield 1
      },
    })
    await api.secrets.get({ namespace: "demo", name: "k", scope: "global" })
    for await (const _ of api.jobs.watch({ id: "job" } as never)) break
    expect(seen).toEqual([
      ["rookery.secrets", "Secrets.get", { namespace: "demo", name: "k", scope: "global" }],
      ["rookery.jobs", "Jobs.watch"],
    ])
    expect((api as any).ext).toBeUndefined()
  })

  test("hosts is the read-only view of rookery.hosts", async () => {
    const seen: unknown[] = []
    const api = makeApi({
      unary: async (facet, method, input) => {
        seen.push([facet, method, input])
        return { hosts: [{ name: "web-1" }] }
      },
      stream: async function* (facet, method, input) {
        seen.push([facet, method, input])
        yield { variant: "synced", value: null }
      },
    })
    const page = await api.hosts.list({ types: ["managed"], states: [], labels: {} })
    expect(page.hosts[0]?.name).toBe("web-1")
    await api.hosts.getByName("web-1")
    for await (const ev of api.hosts.watch({ ids: [] })) expect(ev.variant).toBe("synced")
    expect(seen).toEqual([
      ["rookery.hosts", "Hosts.list", { types: ["managed"], states: [], labels: {} }],
      ["rookery.hosts", "Hosts.getByName", "web-1"],
      ["rookery.hosts", "Hosts.watch", { ids: [] }],
    ])
    expect(Object.keys(api.hosts).sort()).toEqual(["get", "getByName", "list", "watch"])
    // @ts-expect-error the view has no remove
    expect(api.hosts.remove).toBeUndefined()
  })
})

function fakeHost(opts: { refuse?: string } = {}) {
  const calls: Array<{ as?: string; facet: string; method: string; input: unknown }> = []
  const published: string[][] = []
  const transport: HostTransport = {
    unary: async (as, facet, method, input) => {
      calls.push({ ...(as ? { as } : {}), facet, method, input })
      if (opts.refuse === method) throw new SparrowError("permission_denied", "no")
      if (method === "Secrets.get") return new Uint8Array(7)
      return null
    },
    stream: async function* () {},
    facets: (fs) => published.push(fs.map((f) => f.name)),
    log: () => {},
  }
  return { calls, published, transport }
}

describe("the host runtime", () => {
  const plugin = defineServer((rk) => {
    rk.facet("", (f) =>
      f.method(
        "add",
        {
          input: t.struct({ a: t.int, b: t.int }),
          output: t.struct({ sum: t.int, as: t.optional(t.string) }),
        },
        async (ctx, { a, b }) => {
          await ctx.api.secrets.get({ namespace: rk.id, name: "k", scope: "user" })
          return { sum: a + b, as: ctx.user }
        },
      ),
    )
    rk.jobs.handle("demo.sum", { maxAttempts: 5 }, async (job, p) => {
      await job.progress(1, 1, "done")
      await job.step({ id: "sum", name: "Sum", state: "running" })
      return {
        sum: Number(p.a) + Number(p.b),
        stored: (await rk.api.secrets.get({ namespace: rk.id, name: "k", scope: "global" })).length,
      }
    })
  })

  test("runs a relayed call as its person and a job with its token", async () => {
    const { calls, transport } = fakeHost()
    const rt = new HostRuntime("demo", { version: "1.0.0" }, transport)
    const facets = await rt.activate({ default: plugin })
    expect(facets.map((f) => f.name)).toEqual(["rookery.p.demo"])
    expect(calls).toEqual([
      { facet: "rookery.exthost", method: "ExtHost.handle", input: { kind: "demo.sum", maxAttempts: 5 } },
    ])
    const out = await rt.invoke({
      callId: "c1",
      facet: "rookery.p.demo",
      method: "add",
      input: { a: 1, b: 2 },
      principal: "user:ada",
    })
    expect(out).toEqual({ sum: 3, as: "ada" })
    expect(calls[1]).toMatchObject({ as: "c1", facet: "rookery.secrets", method: "Secrets.get" })
    const r = await rt.job({
      callId: "j1",
      kind: "demo.sum",
      id: "job",
      attempt: 1,
      maxAttempts: 5,
      subject: null,
      params: { a: toValue(2), b: toValue(3) },
    })
    expect(r).toEqual(toValue({ sum: 5, stored: 7 }))
    expect(calls[2]).toEqual({
      as: "j1",
      facet: "rookery.exthost",
      method: "ExtHost.jobProgress",
      input: { done: 1, total: 1, note: "done" },
    })
    expect(calls[3]).toEqual({
      as: "j1",
      facet: "rookery.exthost",
      method: "ExtHost.jobStep",
      input: { id: "sum", ordinal: 0, name: "Sum", state: "running" },
    })
    expect(calls[4]).toMatchObject({
      facet: "rookery.secrets",
      method: "Secrets.get",
      input: { namespace: "demo", name: "k", scope: "global" },
    })
  })

  test("a facet declared later is published at once, and goes when disposed", async () => {
    const { published, transport } = fakeHost()
    const rt = new HostRuntime("demo", {}, transport)
    await rt.activate({ default: defineServer(() => {}) })
    const d = rt.rk.facet("extra", (f) => f.method("ping", { input: t.unit, output: t.string }, () => "pong"))
    d.dispose()
    expect(published).toEqual([["rookery.p.demo", "rookery.p.demo.extra"], ["rookery.p.demo"]])
  })

  test("activation fails when a job kind cannot be handled, or is not the plugin's", async () => {
    const refused = new HostRuntime("demo", {}, fakeHost({ refuse: "ExtHost.handle" }).transport)
    await expect(refused.activate({ default: plugin })).rejects.toThrow(/no/)
    const other = new HostRuntime("demo", {}, fakeHost().transport)
    await expect(
      other.activate({ default: defineServer((rk) => void rk.jobs.handle("other.x", () => null)) }),
    ).rejects.toThrow(/demo.<name>/)
    await expect(new HostRuntime("demo", {}, fakeHost().transport).activate({ default: {} })).rejects.toThrow(
      /defineServer/,
    )
  })
})

describe("plugin definitions", () => {
  test("carry a feature's service and the files of the plugin's interface documents", () => {
    const def = definePlugin({
      features: [
        feature("agents", {
          label: "Agents",
          service: { command: ["/opt/demo/bin/agents", "--stdio"], facets: ["agents"] },
        }),
        feature("plain", { label: "Plain" }),
      ],
      interfaces: ["interfaces/agents.cbor"],
    })
    const out = toDefinition("demo", "1.0.0", def, { migrate: false })
    expect(out.features[0].service).toEqual({
      command: ["/opt/demo/bin/agents", "--stdio"],
      account: "agent",
      facets: ["agents"],
    })
    expect(out.features[1].service).toBeUndefined()
    const using = definePlugin({
      features: [
        feature("agents", {
          label: "Agents",
          service: {
            command: ["/opt/demo/bin/agents"],
            facets: ["agents"],
            uses: ["demo.notes", "demo.files@2"],
          },
        }),
      ],
    })
    expect(toDefinition("demo", "1.0.0", using, { migrate: false }).features[0].service?.uses).toEqual([
      "demo.notes",
      "demo.files@2",
    ])
    expect(out.interfaces).toEqual([{ file: "interfaces/agents.cbor" }])
    expect(toDefinition("demo", "1.0.0", definePlugin({}), { migrate: false }).interfaces).toBeUndefined()
  })

  test("what the platform kept for plugins is found by name, for the sandbox to refuse", () => {
    const old = { ...definePlugin({}), collections: [{ name: "notes" }], settings: {}, spaceKinds: [] }
    expect(platformParts(old, { migrateData: () => {} })).toEqual([
      "collections",
      "settings",
      "spaceKinds",
      "migrateData",
    ])
    expect(platformParts(definePlugin({}), { migrate: () => ({}) })).toEqual([])
  })
})

describe("packages", () => {
  type StructDesc = {
    kind: "struct"
    fields: Record<string, { kind: string; of?: { kind: string } }>
    ann?: Record<string, unknown>
  }

  test("a selection is add and remove lists, annotated with its sources, defaults and groups", () => {
    const field = packages({
      label: "Packages",
      help: "Add or remove.",
      sources: ["apt", "recipe"],
      defaults: ["apt:gimp"],
      groups: ["graphics"],
    })
    const desc = field.desc as StructDesc
    expect(desc.kind).toBe("struct")
    expect(desc.fields.add.kind).toBe("list")
    expect(desc.fields.add.of?.kind).toBe("string")
    expect(desc.fields.remove.kind).toBe("list")
    expect(desc.ann).toEqual({
      "rookery.ui.label": "Packages",
      "rookery.ui.help": "Add or remove.",
      "rookery.ui.default": { add: [], remove: [] },
      "rookery.ui.packages": { sources: ["apt", "recipe"], defaults: ["apt:gimp"], groups: ["graphics"] },
    })
  })

  test("without defaults and groups, the annotation has neither", () => {
    const desc = packages({ label: "Packages", sources: ["apt"] }).desc as StructDesc
    expect(desc.ann?.["rookery.ui.packages"]).toEqual({ sources: ["apt"], defaults: [] })
  })

  test("a plugin's catalogue file goes to Rookery, which reads its entries", () => {
    const def = toDefinition("demo", "1.0.0", definePlugin({ catalogue: "catalogue.json" }), {
      migrate: false,
    })
    expect(def.catalogue).toEqual({ file: "catalogue.json" })
  })
})
