// One worker for a built-in host half, such as the documents.
// It imports the plugin's host module and runs it with the SDK's host runtime;
// the shared message loop is in runner.ts, as it is for a plugin's own process.
import { parentPort, workerData } from "node:worker_threads"
import type { ToWorker, WorkerData } from "./protocol"
import { runServer } from "./runner"

const port = parentPort!
runServer(
  workerData as WorkerData,
  (m) => port.postMessage(m),
  (fn) => port.on("message", (m: ToWorker) => fn(m)),
)
