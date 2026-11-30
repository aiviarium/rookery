// The page e2e/editor.ts drives: fields made with the editor module's own createField, as the console makes
// them, and window.__fields to read their values back.

import type { CollabModule } from "../src/editor/api"
import { createField, type Field } from "../src/editor/field"
import { shareProsemirror } from "../src/editor/shared"

const fields: Record<string, Field> = {}
const changes: Record<string, string[]> = {}

function add(id: string, label: string, opts: Parameters<typeof createField>[1]) {
  const wrap = document.createElement("div")
  wrap.className = "row"
  wrap.innerHTML = `<span id="${id}-label">${label}</span>`
  const mount = document.createElement("div")
  mount.id = id
  wrap.append(mount)
  document.querySelector("main")!.append(wrap)
  changes[id] = []
  fields[id] = createField(mount, { labelledBy: `${id}-label`, onChange: (v) => changes[id]!.push(v), ...opts })
}

add("plain", "Plain", { placeholder: "Write something" })
add("rich", "Rich", { placeholder: "Markdown works", features: { formatting: true, shortcuts: true, markdown: true } })
add("readonly", "Read-only", { value: "Can't touch this", readOnly: true })

// People to mention, found after a short wait as a hub would answer; Ada has a picture.
const face = `data:image/svg+xml,${encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 2"><rect width="2" height="2" fill="#b5d94c"/></svg>')}`
const people = [
  { uri: "user://0123456789abcdef0123456789abcdef", label: "Ada Lovelace", detail: "@ada", picture: async () => face },
  { uri: "user://fedcba9876543210fedcba9876543210", label: "Alan Turing", detail: "@alan" },
  { uri: "user://00000000000000000000000000000003", label: "あいこ", detail: "@aiko" },
]
add("mentions", "Mentions", {
  placeholder: "Type @ to mention someone",
  features: { formatting: true, shortcuts: true, markdown: true, mentions: true },
  mentions: {
    search: async (q) => {
      await new Promise((r) => setTimeout(r, 20))
      return q ? people.filter((p) => p.label.toLowerCase().includes(q.toLowerCase()) || p.detail.includes(q.toLowerCase())) : []
    },
  },
})

const uploads: string[] = []
// Blocks and the "/" menu; Image takes a fixed picture at once, where the console asks for an address.
const dot =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mO0+n+tHgAFbAJCz1UPrgAAAABJRU5ErkJggg=="
add("blocks", "Blocks", {
  placeholder: "Type / for blocks",
  features: { formatting: true, shortcuts: true, markdown: true, blocks: true, slash: true, drag: true },
  images: {
    pick: async () => ({ src: dot, alt: "dot" }),
    // Kept as the hub keeps blobs: numbered, and drawn from the picture itself.
    upload: async (f) => {
      uploads.push(f.name)
      const id = `b${uploads.length}`
      return { src: `/blobs/${id}`, alt: f.name.replace(/\.[^.]+$/, ""), blob: `blob://${id}` }
    },
    resolve: async () => dot,
  },
})

// Two fields on one shared document, each with its own Yjs copy and awareness, joined as a provider would join them.
// Yjs comes from the collab module as it is built (/collab.js), loaded as the console loads it: after the editor's
// ProseMirror is shared, with Yjs from the module itself.
shareProsemirror()
let collab: CollabModule | undefined
const src = "/collab.js"
const { default: register } = (await import(src)) as { default: (host: unknown) => void }
register({ module: { facet: "e2e" }, provide: (_key: string, m: CollabModule) => (collab = m) })
const { Y, awarenessProtocol: aw } = collab!.yjs
const docs = [new Y.Doc(), new Y.Doc()]
const presence = docs.map((d) => new aw.Awareness(d))
docs.forEach((d, i) => {
  const other = docs[1 - i]!
  d.on("update", (u: Uint8Array, origin: unknown) => origin !== "peer" && Y.applyUpdate(other, u, "peer"))
  presence[i]!.on("update", ({ added, updated, removed }: Record<string, number[]>, origin: unknown) => {
    if (origin === "peer") return
    const update = aw.encodeAwarenessUpdate(presence[i]!, [...added!, ...updated!, ...removed!])
    aw.applyAwarenessUpdate(presence[1 - i]!, update, "peer")
  })
})
for (const [i, name] of ["Ada", "Alan"].entries()) {
  add(`shared${i}`, `Shared (${name})`, {
    features: { formatting: true, shortcuts: true, markdown: true, blocks: true },
    collab: collab!.bind({ fragment: docs[i]!.getXmlFragment("prosemirror"), awareness: presence[i], user: { name } }),
  })
}

Object.assign(window, { __fields: fields, __changes: changes, __uploads: uploads })
