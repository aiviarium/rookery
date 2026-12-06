// The plugin sandbox (src/sandbox.ts) as rookery serve runs it: one run of bun per call.
import { expect, test } from "bun:test"
import { mkdtempSync, symlinkSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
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
  const ev = codec.decode(codec.typeId("Evaluation")!, r.out) as {
    definition: {
      features: { id: string; facet: Uint8Array; offers: { type: string }[] }[]
      migrates: boolean
    }
    platformParts?: string[]
  }
  expect(ev.platformParts).toBeUndefined()
  const d = ev.definition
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
  expect(status.annotations["rookery.role"]).toBe("status")
  expect(status.annotations["rookery.ui.result"]).toBe("status")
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

// What a definition may not do, tried the ways around the obvious checks. Each plugin tries to make
// a feature of a host file's text or of a process, so a bypass that works shows as a success.
const sdk = 'import { definePlugin } from "@rookery/sdk"\n'
const tmp = () => mkdtempSync(join(process.env.TMPDIR ?? tmpdir(), "sandbox-"))
async function evalSource(src: string, setup?: (dir: string) => void) {
  const dir = tmp()
  writeFileSync(join(dir, "plugin.ts"), src)
  setup?.(dir)
  return run("evaluate", { plugin: "demo", version: "1.0.0", dir, entry: "plugin.ts" })
}
const bypasses: Record<string, string> = {
  "the Function constructor": `${sdk}const f = (() => {}).constructor("return 1")()\nexport default definePlugin({})`,
  "Function by name": `${sdk}new Function("return 1")()\nexport default definePlugin({})`,
  "an async function's constructor": `${sdk}const A = (async () => {}).constructor\nnew A("return 1")\nexport default definePlugin({})`,
  "a computed Bun": `${sdk}const B = (globalThis as any)["Bu" + "n"]\nB.spawnSync(["true"])\nexport default definePlugin({})`,
  "self.Bun": `${sdk}(self as any).Bun.file("/etc/hostname").text()\nexport default definePlugin({})`,
  "process.getBuiltinModule": `${sdk}process.getBuiltinModule("node:child_process").spawnSync("true")\nexport default definePlugin({})`,
  "a dynamic import built from strings": `${sdk}const m = await import("node:" + "child_process")\nm.spawnSync("true")\nexport default definePlugin({})`,
  "import.meta.require": `${sdk}(import.meta as any).require("node:fs")\nexport default definePlugin({})`,
}
for (const [name, src] of Object.entries(bypasses)) {
  test(`a definition cannot reach out through ${name}`, async () => {
    const r = await evalSource(src)
    expect(r.code).not.toBe(0)
    expect(r.err).not.toBe("")
  })
}

test("a link to a file outside the plugin's folder is refused", async () => {
  const outside = tmp()
  writeFileSync(join(outside, "secret.ts"), 'export const secret = "host file"')
  const r = await evalSource(
    `${sdk}import { secret } from "./linked"\nexport default definePlugin({ features: [{ id: "x", label: secret }] as never })`,
    (dir) => symlinkSync(join(outside, "secret.ts"), join(dir, "linked.ts")),
  )
  expect(r.code).not.toBe(0)
  expect(r.err).toContain("outside the plugin's folder")
})

test("platform parts a plugin still declares come back beside its definition", async () => {
  const r = await evalSource(
    `${sdk}export default { ...definePlugin({}), collections: [{ name: "notes" }] }\nexport const migrateData = () => {}\n`,
  )
  expect(r.err).toBe("")
  expect(r.code).toBe(0)
  const ev = codec.decode(codec.typeId("Evaluation")!, r.out) as { platformParts?: string[] }
  expect(ev.platformParts).toEqual(["collections", "migrateData"])
})

test("a link as the entry is refused", async () => {
  const outside = tmp()
  writeFileSync(join(outside, "p.ts"), `${sdk}export default definePlugin({})`)
  const dir = tmp()
  symlinkSync(join(outside, "p.ts"), join(dir, "plugin.ts"))
  const r = await run("evaluate", { plugin: "demo", version: "1.0.0", dir, entry: "plugin.ts" })
  expect(r.code).not.toBe(0)
  expect(r.err).toContain("outside the plugin's folder")
})
