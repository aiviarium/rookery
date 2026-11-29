// One worker for each plugin's server half. It imports the plugin's host module and runs it with the
// SDK's host runtime, whose calls go to the main thread and from there to rookery serve.
import { join } from "node:path"
import { parentPort, workerData } from "node:worker_threads"
import * as sdk from "@rookery/sdk"
import { RookeryError } from "@rookery/sdk/errors"
import { format, HostRuntime } from "@rookery/sdk/runtime/host"
import { bodyOf, Port } from "./port"
import type { LogLevel, ToWorker, WorkerData } from "./protocol"

// From the bundle, a plugin's `import ... from "@rookery/sdk"` gets this host's own SDK: a release
// carries no node_modules. From source, the workspace's package is the same module.
if (!import.meta.url.endsWith(".ts")) {
  Bun.plugin({
    name: "rookery-sdk",
    setup(build) {
      build.module("@rookery/sdk", () => ({ exports: sdk as Record<string, unknown>, loader: "object" }))
    },
  })
}

const data = workerData as WorkerData
const port = new Port(parentPort!)
const log = (level: LogLevel, message: string) => port.post({ type: "log", level, message })

// What a plugin prints goes to rookery serve's log, under its id.
console.log = console.info = (...a: unknown[]) => log("info", format(a))
console.debug = (...a: unknown[]) => log("debug", format(a))
console.warn = (...a: unknown[]) => log("warn", format(a))
console.error = (...a: unknown[]) => log("error", format(a))
process.on("unhandledRejection", (e) => log("error", `unhandled rejection: ${format([e])}`))

const runtime = new HostRuntime(data.plugin, data.manifest, {
  unary: (as, facet, method, input, opts) => port.unary(as, facet, method, input, opts),
  stream: (as, facet, method, input, opts) => port.stream(as, facet, method, input, opts),
  facets: (facets) => port.post({ type: "facets", facets }),
  log,
})

function failure(id: number, e: unknown) {
  const err = RookeryError.from(e)
  if (err.code === "internal" && e instanceof Error && e.stack) log("error", e.stack)
  port.post({ type: "done", id, error: bodyOf(err) })
}

parentPort!.on("message", async (m: ToWorker) => {
  if (port.answer(m)) return
  switch (m.type) {
    case "activate":
      try {
        const mod = await import(join(data.dir, String(data.manifest.entry.server)))
        port.post({ type: "activated", id: m.id, facets: await runtime.activate(mod) })
      } catch (e) {
        failure(m.id, e)
      }
      return
    case "invoke":
      try {
        const emit = m.stream ? (item: unknown) => port.emit(m.invocation.callId, item) : undefined
        port.post({ type: "done", id: m.id, result: await runtime.invoke(m.invocation, emit) })
      } catch (e) {
        failure(m.id, e)
      }
      return
    case "job":
      try {
        port.post({ type: "done", id: m.id, result: await runtime.job(m.job) })
      } catch (e) {
        failure(m.id, e)
      }
      return
    case "cancel":
      runtime.cancel(m.callId, m.reason)
      return
    case "deactivate":
      await runtime.dispose()
      port.post({ type: "done", id: m.id, result: null })
      return
  }
})
