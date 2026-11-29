// The Rookery extension host. rookery serve starts one, as a child process, and speaks Sparrow with
// it over the pipe binding on standard input and output. It runs every plugin's host half in a worker
// and the built-in host halves on this thread. It ends when the session ends.
// First, before anything else is evaluated.
import "./undumpable"
import { stdio } from "@aiviarium/sparrow/pipe"
import { builtins } from "./builtins"
import { Ext } from "./ext"

// Standard output is the protocol's: whatever else is printed goes to standard error, the server's log.
const stderr = (...a: unknown[]) => process.stderr.write(`${a.map(String).join(" ")}\n`)
console.log = console.info = console.debug = console.warn = console.error = stderr
process.on("uncaughtException", (e) => stderr("[host] uncaught exception:", (e as Error)?.stack ?? e))
process.on("unhandledRejection", (e) => stderr("[host] unhandled rejection:", (e as Error)?.stack ?? e))

const ext = new Ext({ builtins, log: stderr })
try {
  const session = await ext.connect(stdio())
  stderr(`[host] ready (pid ${process.pid})`)
  await session.closed
} catch (e) {
  stderr("[host] the session with rookery serve failed:", (e as Error)?.stack ?? e)
  process.exit(1)
}
process.exit(0)
