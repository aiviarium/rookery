// The editor's tables and its menu in happy-dom: Tab past the last cell, deleting a whole table, the line kept
// below a table, an empty code block's Backspace, "Turn into" and the menu's entries. The menu as a person opens it
// (a right-click, a long press) is in e2e/editor-console.ts.

import { expect, test } from "bun:test"
import { TextSelection } from "prosemirror-state"
import { CellSelection } from "prosemirror-tables"
import type { EditorView } from "prosemirror-view"
import { newTable } from "../src/editor/blocks"
import { createField, type Features } from "../src/editor/field"
import { turnInto } from "../src/editor/menu"
import { tableCommands } from "../src/editor/tables"

const features: Features = { formatting: true, markdown: true, blocks: true }

function field(value = "") {
  const el = document.createElement("div")
  document.body.append(el)
  const f = createField(el, { value, features })
  return {
    f,
    done: () => {
      f.destroy()
      el.remove()
    },
  }
}

function key(view: EditorView, name: string, init: KeyboardEventInit = {}) {
  const ev = new KeyboardEvent("keydown", { key: name, bubbles: true, cancelable: true, ...init })
  return view.someProp("handleKeyDown", (h) => h(view, ev)) ?? false
}

/** A field holding one table and the line below it, the caret in its first cell. */
function withTable() {
  const t = field()
  const { view } = t.f
  view.dispatch(view.state.tr.replaceWith(0, view.state.doc.content.size, newTable(view.state.schema)))
  view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, 4)))
  return t
}

const rows = (view: EditorView) => {
  let n = 0
  view.state.doc.descendants((node) => {
    if (node.type.name === "table_row") n++
  })
  return n
}

test("a table that ends the document gets a line below it", () => {
  const t = withTable()
  const kinds: string[] = []
  t.f.view.state.doc.forEach((n) => {
    kinds.push(n.type.name)
  })
  expect(kinds).toEqual(["table", "paragraph"])
  t.done()
})

test("Tab past the last cell adds a row and goes into it", () => {
  const t = withTable()
  const { view } = t.f
  for (let i = 0; i < 8; i++) expect(key(view, "Tab")).toBe(true)
  expect(rows(view)).toBe(3)
  expect(key(view, "Tab")).toBe(true)
  expect(rows(view)).toBe(4)
  expect(view.state.selection.$from.parent.type.name).toBe("paragraph")
  expect(view.state.selection.$from.node(-1).type.name).toBe("table_cell")
  t.done()
})

test("Backspace with every cell selected deletes the table, not just what is in it", () => {
  const t = withTable()
  const { view } = t.f
  const cells: number[] = []
  view.state.doc.descendants((node, pos) => {
    if (node.type.spec.tableRole === "cell" || node.type.spec.tableRole === "header_cell") cells.push(pos)
  })
  view.dispatch(view.state.tr.setSelection(CellSelection.create(view.state.doc, cells[0]!, cells.at(-1)!)))
  expect(key(view, "Backspace")).toBe(true)
  expect(view.state.doc.firstChild!.type.name).toBe("paragraph")
  t.done()
})

test("Backspace in an empty code block makes it a paragraph", () => {
  const t = field("```\n\n```")
  const { view } = t.f
  view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, 1)))
  expect(view.state.doc.firstChild!.type.name).toBe("code_block")
  expect(key(view, "Backspace")).toBe(true)
  expect(view.state.doc.firstChild!.type.name).toBe("paragraph")
  t.done()
})

test("Turn into takes a list item out of its list first", () => {
  const t = field("- one")
  const { view } = t.f
  view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, 3)))
  const s = view.state.schema
  expect(
    turnInto(s, (st, d) => d?.(st.tr.setBlockType(st.selection.from, st.selection.to, s.nodes.heading!, { level: 2 })) ?? true)(
      view.state,
      view.dispatch,
    ),
  ).toBe(true)
  expect(t.f.value()).toBe("## one")
  t.done()
})

test("the menu: clipboard entries always, formatting with a selection, the table's entries in a table", () => {
  const t = field("hello")
  const { view } = t.f
  const labels = () => t.f.menu().map((m) => m.label)
  expect(labels()).toEqual(["Cut", "Copy", "Paste", "Select all", "Turn into"])
  view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, 1, 6)))
  expect(labels()).toContain("Format")
  const bold = t.f
    .menu()
    .find((m) => m.label === "Format")!
    .items!.find((m) => m.label === "Bold")!
  bold.run!()
  expect(t.f.value()).toBe("**hello**")
  t.done()

  const tt = withTable()
  expect(tt.f.menu().map((m) => m.label)).toContain("Table")
  // Merge needs several cells and split a merged one: neither applies to the caret in one cell.
  expect(tableCommands(tt.f.view.state).map((c) => c.key)).toEqual([
    "row-above",
    "row-below",
    "col-left",
    "col-right",
    "header",
    "del-row",
    "del-col",
    "del-table",
  ])
  tt.done()
})
