// A worker that runs an upgrade's migrateData: the export of plugin.ts, called with a tx that reads
// and writes the plugin's collections as the plugin and alters them through ExtHost.alter, and the
// version the upgrade is from. It ends when the function returns.
import { join } from "node:path"
import { parentPort, workerData } from "node:worker_threads"
import type { MigrationTx } from "@rookery/sdk"
import * as sdk from "@rookery/sdk"
import { makeApi } from "@rookery/sdk/api"
import { makeData } from "@rookery/sdk/data"
import { RookeryError } from "@rookery/sdk/errors"
import { format } from "@rookery/sdk/runtime/host"
import { bodyOf, Port } from "./port"
import type { MigrateDataData, ToWorker } from "./protocol"

// As in worker.ts: from the bundle, plugin.ts's `import ... from "@rookery/sdk"` gets this host's SDK.
if (!import.meta.url.endsWith(".ts")) {
  Bun.plugin({
    name: "rookery-sdk",
    setup(build) {
      build.module("@rookery/sdk", () => ({ exports: sdk as Record<string, unknown>, loader: "object" }))
    },
  })
}

const t = workerData as MigrateDataData
const port = new Port(parentPort!)
parentPort!.on("message", (m: ToWorker) => {
  port.answer(m)
})

const api = makeApi({
  unary: (facet, method, input, opts) => port.unary(undefined, facet, method, input, opts),
  stream: (facet, method, input, opts) => port.stream(undefined, facet, method, input, opts),
})
const data = makeData(api, t.plugin)
const alter = async (step: Record<string, string>) => {
  await port.unary(undefined, "rookery.exthost", "ExtHost.alter", step)
}

const tx: MigrationTx = {
  each: (collection) => data.collection(collection).scan({ limit: 500 }),
  insert: (collection, values, opts) => data.collection(collection).insert(values, opts),
  update: (collection, id, patch) => data.collection(collection).update(id, patch),
  delete: async (collection, id) => {
    await data.collection(collection).delete(id)
  },
  renameField: (collection, from, to) => alter({ op: "renameField", collection, from, to }),
  dropField: (collection, field) => alter({ op: "dropField", collection, field }),
  renameCollection: (from, to) => alter({ op: "renameCollection", collection: from, to }),
  dropCollection: (collection) => alter({ op: "dropCollection", collection }),
  purgeTrash: (collection) => alter({ op: "purgeTrash", collection }),
  log: (...args) => port.post({ type: "log", level: "info", message: `[migrateData] ${format(args)}` }),
}

// Not a top-level await: a worker's messages are dispatched only once its module has been evaluated.
async function run() {
  const mod = await import(join(t.dir, t.entry))
  if (typeof mod.migrateData !== "function")
    throw new RookeryError("invalid_argument", `${t.entry} exports no migrateData`)
  await mod.migrateData(tx, t.from)
}

run().then(
  () => port.post({ type: "done", id: 0, result: null }),
  (e) => port.post({ type: "done", id: 0, error: bodyOf(e) }),
)
