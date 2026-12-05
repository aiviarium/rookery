// The plugin sandbox: one run evaluates a plugin's plugin.ts (rookery.plugin Sandbox.evaluate) or
// calls its migrate (Sandbox.migrate). rookery serve and rookery plugin check run it as
//
//   bun sandbox.js METHOD TIMEOUT_MS MEMORY_MB < input
//
// with the input encoded as the method's input type on standard input, and read the output, encoded
// as its output type, from standard output; an error is a line on standard error and a non-zero exit.
// This thread bundles plugin.ts with its own files and nothing else but @rookery/sdk, and refuses a
// bundle that imports anything at run time. A worker with no environment evaluates the bundle with
// fetch, Bun's files, processes and sockets, and require taken away. It is stopped, and the run ends,
// when it takes longer than TIMEOUT_MS or the process grows past MEMORY_MB.
import { realpathSync } from "node:fs"
import { dirname, isAbsolute, relative, resolve } from "node:path"
import { Worker } from "node:worker_threads"
import { sandboxCodec } from "@rookery/sdk/plugin"
import type { SandboxData, SandboxReply } from "./protocol"

const fail = (code: number, msg: string): never => {
  process.stderr.write(`${msg}\n`)
  process.exit(code)
}

const [method = "", timeoutArg = "10000", memoryArg = "512"] = process.argv.slice(2)
const timeoutMs = Number(timeoutArg)
const memoryBytes = Number(memoryArg) * 1024 * 1024
const { codec, facet } = sandboxCodec()
const m = facet.services[0]?.methods.find((x) => x.name === method)
if (!m) fail(64, `the sandbox has no method ${method}`)

const timer = setTimeout(() => fail(2, `plugin.ts did not finish within ${timeoutMs} ms`), timeoutMs)
const watch = setInterval(() => {
  if (process.memoryUsage().rss > memoryBytes) fail(3, `plugin.ts used more than ${memoryArg} MB`)
}, 20)

const input = codec.decode(m!.input, new Uint8Array(await Bun.stdin.arrayBuffer())) as {
  dir: string
  entry: string
}
// Links are resolved first: a file counts as inside the folder only where it really is.
const real = (p: string) => {
  try {
    return realpathSync(p)
  } catch {
    return p
  }
}
const dir = real(resolve(input.dir))
const entry = real(resolve(dir, input.entry))
const inside = (p: string) => {
  const r = relative(dir, p)
  return r !== "" && r !== ".." && !r.startsWith("../") && !isAbsolute(r)
}
if (!inside(entry)) fail(1, `${input.entry} is outside the plugin's folder`)

const built = await Bun.build({
  entrypoints: [entry],
  target: "bun",
  format: "esm",
  external: ["@rookery/sdk"],
  throw: false,
  plugins: [
    {
      name: "rookery-sandbox",
      setup(build) {
        build.onResolve({ filter: /.*/ }, (a) => {
          if (a.path === "@rookery/sdk") return undefined
          if (a.path.startsWith(".") || isAbsolute(a.path)) {
            const p = resolve(a.importer ? dirname(a.importer) : dir, a.path)
            if (a.importer && !inside(real(p))) return { path: a.path, namespace: "denied" }
            return undefined
          }
          return { path: a.path, namespace: "denied" }
        })
        // Every file the bundle takes in is checked again by its real path, whatever resolved to it.
        build.onLoad({ filter: /.*/ }, (a) => {
          if (!inside(real(a.path))) throw new Error(`${a.path} is outside the plugin's folder`)
          return undefined
        })
        build.onLoad({ filter: /.*/, namespace: "denied" }, (a) => {
          throw new Error(`plugin.ts may import only @rookery/sdk and its own files, not ${a.path}`)
        })
      },
    },
  ],
})
if (!built.success) fail(1, built.logs.map(String).join("\n"))
const code = await built.outputs[0]!.text()
for (const imp of new Bun.Transpiler({ loader: "js" }).scanImports(code)) {
  if (imp.path !== "@rookery/sdk")
    fail(1, `plugin.ts may import only @rookery/sdk and its own files, not ${imp.path}`)
}
// Whitespace and comments are gone from the minified copy, so `import /* x */ (` is `import(`. The
// check holds whatever the argument is built from, and `import.meta` has Bun's own require.
const flat = new Bun.Transpiler({ loader: "js", minifyWhitespace: true }).transformSync(code)
if (
  /\bimport\s*\(|\brequire\s*\(|\bimport\s*\.\s*meta/.test(flat) ||
  /\bimport\s*\(|\bimport\s*\.\s*meta/.test(code)
)
  fail(1, "plugin.ts may not import modules at run time")

const worker = new Worker(
  new URL(import.meta.url.endsWith(".ts") ? "./sandbox-worker.ts" : "./sandbox-worker.js", import.meta.url),
  {
    env: {},
    workerData: { method, input, code } satisfies SandboxData,
  },
)
worker.on("error", (e) => fail(1, String((e as Error)?.message ?? e)))
worker.on("exit", (c) => fail(1, `plugin.ts's worker ended (${c})`))
worker.on("message", (r: SandboxReply) => {
  if ("error" in r) fail(1, r.error)
  const out = codec.encode(m!.output, (r as { result: unknown }).result)
  clearTimeout(timer)
  clearInterval(watch)
  process.stdout.write(out, () => process.exit(0))
})
