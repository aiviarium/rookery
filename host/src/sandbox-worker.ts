// The sandbox's worker (sandbox.ts): it takes away what a definition has no use for, then evaluates
// the bundle of plugin.ts and answers its definition, or what its migrate makes of a config value.
import { parentPort, workerData } from "node:worker_threads"
import * as sdk from "@rookery/sdk"
import { isDefinition, toDefinition } from "@rookery/sdk/plugin"
import { fromValueMap, toValueMap } from "@rookery/sdk/value"
import type { SandboxData } from "./protocol"

const data = workerData as SandboxData
const post = parentPort!.postMessage.bind(parentPort!)

Bun.plugin({
  name: "rookery-sdk",
  setup(build) {
    build.module("@rookery/sdk", () => ({ exports: sdk as Record<string, unknown>, loader: "object" }))
  },
})

const denied = (what: string) => () => {
  throw new Error(
    `plugin.ts may not use ${what}: a definition declares what the plugin brings, it does nothing`,
  )
}
const g = globalThis as Record<string, unknown>
for (const k of ["fetch", "WebSocket", "XMLHttpRequest", "EventSource", "require", "eval"]) g[k] = denied(k)
// The bundle names Bun as __sandboxBun (sandbox.ts), which keeps what a definition may use of it.
const bunDenied = new Set([
  "spawn",
  "spawnSync",
  "file",
  "write",
  "connect",
  "listen",
  "serve",
  "udpSocket",
  "$",
  "openInEditor",
  "plugin",
  "env",
  "stdin",
  "stdout",
  "stderr",
  "mmap",
  "dns",
  "s3",
  "sql",
  "SQL",
  "redis",
  "Glob",
  "build",
])
g.__sandboxBun = new Proxy(Bun, {
  get: (target, k) =>
    typeof k === "string" && bunDenied.has(k) ? denied(`Bun.${k}`) : Reflect.get(target, k),
})
const proc = process as unknown as Record<string, unknown>
for (const k of ["binding", "dlopen", "kill", "exit"]) proc[k] = denied(`process.${k}`)
process.env = {}

async function run() {
  const mod = await import(`data:text/javascript;base64,${Buffer.from(data.code).toString("base64")}`)
  const def = mod.default
  if (!isDefinition(def)) throw new Error("plugin.ts must `export default definePlugin({ ... })`")
  if (data.method === "evaluate") {
    const i = data.input as { plugin: string; version: string }
    return toDefinition(i.plugin, i.version, def, {
      migrate: typeof mod.migrate === "function",
      migrateData: typeof mod.migrateData === "function",
    })
  }
  const i = data.input as { feature: string; from: string; config: unknown }
  if (typeof mod.migrate !== "function") throw new Error("plugin.ts exports no migrate")
  const out = await mod.migrate(i.feature, i.from, fromValueMap(i.config as never))
  if (typeof out !== "object" || out === null)
    throw new Error(`migrate answered ${String(out)}, not a config value`)
  return toValueMap(out)
}

run().then(
  (result) => post({ result }),
  (e) => post({ error: String((e as Error)?.message ?? e) }),
)
