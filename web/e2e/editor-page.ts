// The page e2e/editor.ts drives: three fields made with the editor module's own createField, as the console makes
// them, and window.__fields to read their values back.

import { createField, type Field } from "../src/editor/field"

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

Object.assign(window, { __fields: fields, __changes: changes })
