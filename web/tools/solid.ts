// Building and testing the module: .tsx through Solid's compiler (it keeps the types, which Bun then strips),
// and a copy of the UI kit's sources from Sparrow's client for tests and the type check.

import { cpSync, existsSync, mkdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { transform } from "@solidjs/compiler"
import type { BunPlugin } from "bun"

export const webDir = resolve(dirname(fileURLToPath(import.meta.url)), "..")

/** Sparrow's checkout: $SPARROW_DIR, else ../sparrow next to the repository, as go.work and host/ have it. */
export function sparrowDir(): string {
  const dir = process.env.SPARROW_DIR || resolve(webDir, "..", "..", "sparrow")
  if (!existsSync(join(dir, "client", "src", "ui", "kit", "index.ts"))) {
    throw new Error(`Sparrow's client is not at ${dir}; check it out there (branch rookery-prereqs) or set SPARROW_DIR`)
  }
  return realpathSync(dir)
}

/** Compiles .tsx with Solid 2's compiler for @solidjs/web; dev adds Solid's development checks. */
export function solidTsx(opts: { dev?: boolean } = {}): BunPlugin {
  return {
    name: "solid-tsx",
    setup(build) {
      build.onLoad({ filter: /\.tsx$/ }, async ({ path }) => {
        const source = await Bun.file(path).text()
        const out = transform(source, { filename: path, generate: "dom", moduleName: "@solidjs/web", dev: !!opts.dev })
        return { contents: out.code, loader: "ts" }
      })
    },
  }
}

/**
 * Copies the UI kit's sources (spec/ui.md) from Sparrow's client into web/.kit, where tests and tsc resolve
 * @aiviarium/sparrow-client/ui. A copy, not a path, so the kit imports this package's Solid and ui-sdk: a page
 * serves one copy of each to the client and every module (spec/ui.md 1), and two in a test would not share
 * their reactivity. It is written again only when Sparrow's sources change.
 */
export function syncKit(): string {
  const src = join(sparrowDir(), "client", "src", "ui")
  const dst = join(webDir, ".kit", "ui")
  const stamp = join(webDir, ".kit", "from")
  const files = ["kit", "common.ts", "icon-data.ts"]
  const sig = files
    .flatMap((f) => {
      const p = join(src, f)
      if (!f.endsWith(".ts")) return [...new Bun.Glob("**/*").scanSync(p)].sort().map((x) => join(p, x))
      return [p]
    })
    .map((p) => `${p}:${Bun.hash(readFileSync(p)).toString(16)}`)
    .join("\n")
    .concat("\nhull shim 1")
  if (existsSync(stamp) && readFileSync(stamp, "utf8") === sig) return dst
  rmSync(join(webDir, ".kit"), { recursive: true, force: true })
  mkdirSync(dst, { recursive: true })
  for (const f of files) cpSync(join(src, f), join(dst, f), { recursive: true })
  // The kit names the client's hull for a type only; the module takes that type from the client package.
  writeFileSync(join(webDir, ".kit", "hull.ts"), 'export type { ModuleHost } from "@aiviarium/sparrow-client"\n')
  writeFileSync(stamp, sig)
  return dst
}
