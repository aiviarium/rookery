// Build plugins for the code module (src/code), so Monaco ends up in one file, as every module is:
//   - the editor worker is built on its own and embedded as text (rk-worker:editor), started from a Blob
//   - the .css files the VS Code packages import become code that adds a <style> element
//   - the files of the default extensions (grammars, language configurations, themes) become data: URLs: they
//     are read from `new URL("./resources/x", import.meta.url)`, which is no place in a module that is one file
//   - a fix to Monaco's focus tracking, which throws when the window it tracks loses focus (see codePatches)
//   - the Oniguruma WebAssembly of the TextMate tokenizer is embedded and fetched from a Blob URL

import { readFileSync } from "node:fs"
import { dirname, join } from "node:path"
import type { BunPlugin } from "bun"
import { webDir } from "./solid"

/** Builds a worker's entry (src/code/<name>.worker.ts) to one file's text. It runs before the module's build: a build inside a plugin hangs. */
export async function buildWorker(name: string): Promise<string> {
  const res = await Bun.build({
    entrypoints: [join(webDir, "src", "code", `${name}.worker.ts`)],
    target: "browser",
    format: "esm",
    minify: true,
  })
  if (!res.success || !res.outputs[0]) throw new Error(`worker ${name}: ${res.logs.join("\n")}`)
  return res.outputs[0].text()
}

export function codeWorkers(sources: Record<string, string>): BunPlugin {
  return {
    name: "rookery-code-workers",
    setup(build) {
      build.onResolve({ filter: /^rk-worker:/ }, (args) => ({
        path: args.path.slice("rk-worker:".length),
        namespace: "rk-worker",
      }))
      build.onLoad({ filter: /.*/, namespace: "rk-worker" }, (args) => {
        const source = sources[args.path]
        if (source === undefined) throw new Error(`no worker ${args.path}`)
        return { contents: `export default ${JSON.stringify(source)}`, loader: "js" }
      })
    },
  }
}

export function codeStyles(): BunPlugin {
  return {
    name: "rookery-code-styles",
    setup(build) {
      build.onLoad({ filter: /\.css$/ }, ({ path }) => {
        const css = readFileSync(path, "utf8")
        const code = `const s = document.createElement("style")\ns.textContent = ${JSON.stringify(css)}\ndocument.head.appendChild(s)\n`
        return { contents: code, loader: "js" }
      })
    },
  }
}

const ONIG = /\(\s*new URL\('[^']*onig\.wasm',\s*import\.meta\.url\)\s*\)\.href/g

export function codeWasm(): BunPlugin {
  return {
    name: "rookery-code-wasm",
    setup(build) {
      build.onResolve({ filter: /^rk-wasm:onig$/ }, () => ({ path: "onig", namespace: "rk-wasm" }))
      build.onLoad({ filter: /.*/, namespace: "rk-wasm" }, () => {
        const wasm = join(
          webDir,
          "node_modules",
          "@codingame",
          "monaco-vscode-textmate-service-override",
          "external",
          "vscode-oniguruma",
          "release",
          "onig.wasm",
        )
        const b64 = readFileSync(wasm).toString("base64")
        const code = [
          `let url`,
          `export default function onigUrl() {`,
          `  if (!url) {`,
          `    const bin = atob(${JSON.stringify(b64)})`,
          `    const bytes = new Uint8Array(bin.length)`,
          `    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)`,
          `    url = URL.createObjectURL(new Blob([bytes], { type: "application/wasm" }))`,
          `  }`,
          `  return url`,
          `}`,
        ].join("\n")
        return { contents: code, loader: "js" }
      })
      build.onLoad({ filter: /(textMateTokenizationFeatureImpl|threadedBackgroundTokenizerFactory)\.js$/ }, ({ path }) => {
        const src = readFileSync(path, "utf8")
        if (!ONIG.test(src)) throw new Error(`${path}: the onig.wasm URL is not where the build expects it`)
        ONIG.lastIndex = 0
        return { contents: `import onigUrl from "rk-wasm:onig"\n${src.replace(ONIG, "onigUrl()")}`, loader: "js" }
      })
    },
  }
}

const RESOURCE = /new URL\('(\.\/resources\/[^']+)',\s*import\.meta\.url\)\.(?:toString\(\)|href)/g

/** A default extension's files, read at build time into the code that registers them. */
export function codeExtensionFiles(): BunPlugin {
  return {
    name: "rookery-code-extension-files",
    setup(build) {
      build.onLoad({ filter: /monaco-vscode-[a-z-]+-default-extension[\\/]index\.js$/ }, ({ path }) => {
        const dir = dirname(path)
        const src = readFileSync(path, "utf8")
        const code = src.replace(RESOURCE, (_all, file: string) => {
          const bytes = readFileSync(join(dir, file))
          const type = file.endsWith(".svg") ? "image/svg+xml" : file.endsWith(".json") ? "application/json" : "text/plain"
          return JSON.stringify(`data:${type};base64,${bytes.toString("base64")}`)
        })
        return { contents: code, loader: "js" }
      })
    },
  }
}

const FOCUS = "(isHTMLElement(element) ? getWindow(element) : element).setTimeout("

/**
 * Monaco's trackFocus asks isHTMLElement(element) before it picks the window to set its timer on, and for the window
 * itself (which the standalone services track) that answer is no and getWindow(window) is undefined: every blur
 * with focus in the window then throws. A window has setTimeout; so use it.
 */
export function codePatches(): BunPlugin {
  return {
    name: "rookery-code-patches",
    setup(build) {
      build.onLoad({ filter: /monaco-vscode-api[\\/]vscode[\\/]src[\\/]vs[\\/]base[\\/]browser[\\/]dom\.js$/ }, ({ path }) => {
        const src = readFileSync(path, "utf8")
        if (!src.includes(FOCUS))
          throw new Error(`${path}: the focus tracker is not where the build expects it; has Monaco changed it?`)
        return {
          contents: src.replace(FOCUS, "(typeof element.setTimeout === 'function' ? element : getWindow(element)).setTimeout("),
          loader: "js",
        }
      })
    },
  }
}
