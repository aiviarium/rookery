// The plugin sandbox (src/sandbox.ts) as rookery serve runs it: one run of bun per call.
import { expect, test } from "bun:test"
import { join } from "node:path"
import { schema } from "@aiviarium/sparrow"
import { sandboxCodec } from "@rookery/sdk/plugin"

const { codec } = sandboxCodec()
const script = join(import.meta.dir, "../src/sandbox.ts")
const fixture = (name: string) => join(import.meta.dir, "fixtures/def", name)

async function run(method: string, input: Record<string, unknown>, timeoutMs = 5000) {
  const inType = method === "evaluate" ? "Evaluate" : "Migrate"
  const p = Bun.spawn([process.execPath, script, method, String(timeoutMs), "512"], {
    stdin: codec.encode(codec.typeId(inType)!, input),
    stdout: "pipe",
    stderr: "pipe",
    env: {},
  })
  const [out, err, code] = await Promise.all([
    new Response(p.stdout).arrayBuffer(),
    new Response(p.stderr).text(),
    p.exited,
  ])
  return { code, err: err.trim(), out: new Uint8Array(out) }
}

const evaluate = (name: string, timeoutMs?: number) =>
  run("evaluate", { plugin: "demo", version: "1.2.0", dir: fixture(name), entry: "plugin.ts" }, timeoutMs)

test("a definition evaluates to the feature's facet, config and actions", async () => {
  const r = await evaluate("good")
  expect(r.err).toBe("")
  expect(r.code).toBe(0)
  const d = codec.decode(codec.typeId("PluginDefinition")!, r.out) as {
    features: { id: string; facet: Uint8Array; offers: { type: string }[] }[]
    migrates: boolean
  }
  expect(d.migrates).toBe(true)
  expect(d.features[0]!.id).toBe("engine")
  expect(d.features[0]!.offers[0]!.type).toBe("box")
  const f = schema.decodeFacet(d.features[0]!.facet)
  expect(f.name).toBe("demo.engine")
  const config = f.types.find((t) => t.name === "Config")
  expect(config?.kind).toBe("struct")
  const field = config?.kind === "struct" ? config.fields[0] : undefined
  expect(field?.annotations["rookery.ui.label"]).toBe("Sysbox")
  const methods = f.services[0]!.methods
  const status = methods.find((m) => m.name === "status")!
  expect(status.annotations["sparrow.level"]).toBe("manage")
  expect(status.annotations["rookery.extends"]).toEqual(["status"])
  expect(methods.find((m) => m.name === "login")!.output).toEqual([4])
})

test("a definition that reaches for the network fails", async () => {
  const r = await evaluate("net")
  expect(r.code).not.toBe(0)
  expect(r.err).toContain("may not use fetch")
})

test("a definition that reaches for files fails", async () => {
  const r = await evaluate("fs")
  expect(r.code).not.toBe(0)
  expect(r.err).toContain("may import only @rookery/sdk")
})

test("a definition that does not finish is stopped", async () => {
  const r = await evaluate("slow", 500)
  expect(r.code).not.toBe(0)
  expect(r.err).toContain("did not finish")
})

test("migrate carries a config value", async () => {
  const r = await run("migrate", {
    dir: fixture("good"),
    entry: "plugin.ts",
    feature: "engine",
    from: "1.0.0",
    config: { sysbox: { variant: "text", value: "yes" } },
  })
  expect(r.err).toBe("")
  const v = codec.decode(codec.typeId("ValueMap")!, r.out) as Map<string, { variant: string; value: unknown }>
  const got =
    v instanceof Map ? v.get("sysbox") : (v as Record<string, { variant: string; value: unknown }>).sysbox
  expect(got).toEqual({ variant: "bool", value: true })
})
