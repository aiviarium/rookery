// Builds the modules into rookery/console/bundle: console.js, editor.js, the lazy rich-text editor, and
// collab.js, the lazy Yjs for fields on shared documents, which uses editor.js's ProseMirror. Each is
// one minified ES module, which rookery embeds, signs with the web root key, and serves through the hub
// (web.modules of rookery.console). Solid, @solidjs/web, the UI kit, the client and ui-sdk stay imports: the page
// that loads the modules serves one copy of each (spec/ui.md 1).

import { mkdirSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { buildWorker, codeExtensionFiles, codePatches, codeStyles, codeWasm, codeWorkers } from "./code"
import { sharedProsemirror } from "./shared"
import { solidTsx, webDir } from "./solid"

const out = join(webDir, "..", "rookery", "console", "bundle")

const external = [
  "solid-js",
  "solid-js/*",
  "@solidjs/web",
  "@solidjs/web/*",
  "@aiviarium/sparrow-client",
  "@aiviarium/sparrow-client/*",
  "@ui-sdk/*",
]

// noVNC is MPL-2.0: the bundle says which version it carries and where its source is.
const novnc = (await Bun.file(join(webDir, "node_modules", "@novnc", "novnc", "package.json")).json()) as { version: string }
const banner = `// Includes noVNC ${novnc.version} (lib/rfb and what it imports), MPL-2.0; source: https://github.com/novnc/noVNC/tree/v${novnc.version}`

const pkg = (await Bun.file(join(webDir, "package.json")).json()) as { version: string }
mkdirSync(out, { recursive: true })

async function build(entry: string, file: string, banner?: string, more: import("bun").BunPlugin[] = []) {
  const res = await Bun.build({
    entrypoints: [join(webDir, "src", entry)],
    target: "browser",
    format: "esm",
    minify: true,
    external,
    banner,
    plugins: [solidTsx(), ...more],
  })
  if (!res.success) {
    for (const l of res.logs) console.error(l)
    process.exit(1)
  }
  const [js] = res.outputs
  if (!js || res.outputs.length !== 1) throw new Error(`${entry}: expected one output, got ${res.outputs.length}`)
  const code = await js.text()
  writeFileSync(join(out, file), code.endsWith("\n") ? code : `${code}\n`)
  console.log(`rookery/console/bundle/${file}: ${code.length} bytes, version ${pkg.version}`)
}

await build("index.tsx", "console.js", banner)
await build("editor/module.ts", "editor.js")
await build("editor/collab-module.ts", "collab.js", undefined, [sharedProsemirror()])
await build("code/module.ts", "code.js", undefined, [
  codeWorkers({ editor: await buildWorker("editor"), textmate: await buildWorker("textmate") }),
  codeStyles(),
  codeWasm(),
  codeExtensionFiles(),
  codePatches(),
])
writeFileSync(join(out, "version"), `${pkg.version}\n`)
