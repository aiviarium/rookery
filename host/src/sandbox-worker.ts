// The sandbox's worker (sandbox.ts): it takes away what a definition has no use for, then evaluates
// the bundle of plugin.ts and answers its definition, or what its migrate makes of a config value.
import { parentPort, workerData } from "node:worker_threads"
import * as sdk from "@rookery/sdk"
import { isDefinition, platformParts, toDefinition } from "@rookery/sdk/plugin"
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
const lock = (o: object, k: string, v: unknown) =>
  Object.defineProperty(o, k, { value: v, writable: false, configurable: false })
// The other ways to the Function constructor: every function reaches it through its prototype.
const fnProtos = [
  Function.prototype,
  Object.getPrototypeOf(async () => {}),
  Object.getPrototypeOf(function* () {}),
  Object.getPrototypeOf(async function* () {}),
]
for (const p of fnProtos) lock(p, "constructor", denied("the Function constructor"))
for (const k of [
  "fetch",
  "WebSocket",
  "XMLHttpRequest",
  "EventSource",
  "require",
  "eval",
  "Worker",
  "SharedWorker",
  "Function",
])
  lock(g, k, denied(k))
// Bun's global cannot be removed or replaced, so what a definition has no use for is taken out of
// the object itself (the bundle may still say Bun, globalThis.Bun, self.Bun or globalThis["Bu"+"n"]).
const bunDenied = [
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
  "S3Client",
  "sql",
  "SQL",
  "postgres",
  "redis",
  "RedisClient",
  "secrets",
  "Glob",
  "build",
  "fetch",
  "FFI",
  "unsafe",
  "cron",
  "Terminal",
  "WebView",
  "Archive",
  "FileSystemRouter",
  "registerMacro",
  "resolve",
  "resolveSync",
  "which",
  "main",
  "argv",
  "cwd",
  "gc",
  "generateHeapSnapshot",
  "embeddedFiles",
]
for (const k of bunDenied) {
  try {
    lock(Bun, k, denied(`Bun.${k}`))
  } catch {
    try {
      delete (Bun as unknown as Record<string, unknown>)[k]
    } catch {}
  }
}
const proc = process as unknown as Record<string, unknown>
for (const k of [
  "binding",
  "dlopen",
  "kill",
  "exit",
  "getBuiltinModule",
  "_linkedBinding",
  "openStdin",
  "abort",
  "chdir",
  "reallyExit",
  "_rawDebug",
])
  lock(proc, k, denied(`process.${k}`))
for (const k of ["mainModule", "moduleLoadList"]) lock(proc, k, undefined)
process.env = {}

async function run() {
  const mod = await import(`data:text/javascript;base64,${Buffer.from(data.code).toString("base64")}`)
  const def = mod.default
  if (!isDefinition(def)) throw new Error("plugin.ts must `export default definePlugin({ ... })`")
  if (data.method === "evaluate") {
    const i = data.input as { plugin: string; version: string }
    const definition = toDefinition(i.plugin, i.version, def, { migrate: typeof mod.migrate === "function" })
    // Rookery refuses a plugin that still declares platform parts; that
    // plugin alone, so the sandbox answers them rather than failing.
    const parts = platformParts(def, mod)
    return parts.length ? { definition, platformParts: parts } : { definition }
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
