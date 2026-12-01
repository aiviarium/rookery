// A build plugin for the collab module: its prosemirror-* imports become reads of the editor module's copy
// (src/editor/shared.ts), so the module carries no ProseMirror of its own.

import type { BunPlugin } from "bun"

const PACKAGES = ["prosemirror-keymap", "prosemirror-model", "prosemirror-state", "prosemirror-view"]

export function sharedProsemirror(): BunPlugin {
  return {
    name: "rookery-shared-prosemirror",
    setup(build) {
      build.onResolve({ filter: /^prosemirror-(keymap|model|state|view)$/ }, (args) => ({
        path: args.path,
        namespace: "rk-shared",
      }))
      build.onLoad({ filter: /.*/, namespace: "rk-shared" }, async (args) => {
        if (!PACKAGES.includes(args.path)) throw new Error(`not shared: ${args.path}`)
        const names = Object.keys(await import(args.path)).filter((n) => n !== "default" && /^[A-Za-z_$][\w$]*$/.test(n))
        const lines = [
          `const pm = globalThis[Symbol.for("rookery.console.editor/prosemirror")]?.[${JSON.stringify(args.path)}]`,
          `if (!pm) throw new Error("the collab module needs the editor module loaded first")`,
          ...names.map((n) => `export const ${n} = pm.${n}`),
        ]
        return { contents: lines.join("\n"), loader: "js" }
      })
    },
  }
}
