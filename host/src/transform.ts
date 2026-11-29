// A worker that runs one transform step of a plugin's migration: the default export of
// migrations/<name>.ts, called with a tx that reads and writes the plugin's collections as the
// plugin. It ends when the function returns.
import { join } from "node:path"
import { parentPort, workerData } from "node:worker_threads"
import type { MigrationTx } from "@rookery/sdk"
import { makeApi } from "@rookery/sdk/api"
import { makeData } from "@rookery/sdk/data"
import { RookeryError } from "@rookery/sdk/errors"
import { format } from "@rookery/sdk/runtime/host"
import { bodyOf, Port } from "./port"
import type { ToWorker, TransformData } from "./protocol"

const t = workerData as TransformData
const port = new Port(parentPort!)
parentPort!.on("message", (m: ToWorker) => {
  port.answer(m)
})

const data = makeData(
  makeApi({
    unary: (facet, method, input, opts) => port.unary(undefined, facet, method, input, opts),
    stream: (facet, method, input, opts) => port.stream(undefined, facet, method, input, opts),
  }),
  t.plugin,
)

const tx: MigrationTx = {
  each: (collection) => data.collection(collection).scan({ limit: 500 }),
  insert: (collection, values, opts) => data.collection(collection).insert(values, opts),
  update: (collection, id, patch) => data.collection(collection).update(id, patch),
  delete: async (collection, id) => {
    await data.collection(collection).delete(id)
  },
  log: (...args) => port.post({ type: "log", level: "info", message: `[${t.name}] ${format(args)}` }),
}

// Not a top-level await: a worker's messages are dispatched only once its module has been evaluated.
async function run() {
  const mod = await import(join(t.dir, "migrations", `${t.name}.ts`))
  const fn = mod.default ?? mod[t.name]
  if (typeof fn !== "function")
    throw new RookeryError(
      "invalid_argument",
      `migrations/${t.name}.ts must \`export default async (tx) => { ... }\``,
    )
  await fn(tx)
}

run().then(
  () => port.post({ type: "done", id: 0, result: null }),
  (e) => port.post({ type: "done", id: 0, error: bodyOf(e) }),
)
