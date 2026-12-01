// The field's own menu, for a right-click or a long press: the clipboard and select all, formatting for a
// selection, turning the block at the caret into another kind, and a table's rows and columns. The view draws it
// with the kit's menu; this only says what is in it.

import { lift, selectAll, setBlockType, toggleMark, wrapIn } from "prosemirror-commands"
import type { MarkType, Schema } from "prosemirror-model"
import { liftListItem, wrapInList } from "prosemirror-schema-list"
import { type Command, type EditorState, Selection, TextSelection, type Transaction } from "prosemirror-state"
import { CellSelection } from "prosemirror-tables"
import type { EditorView } from "prosemirror-view"
import { tableCommands } from "./tables"

/** An entry of the field's menu: an action, or a group of them shown as a menu of their own. */
export interface FieldMenuItem {
  label: string
  /** A kit icon name. */
  icon?: string
  danger?: boolean
  disabled?: boolean
  run?: () => void
  /** A submenu, opened in place of this menu. */
  items?: FieldMenuItem[]
}

/** How the menu reads and writes the clipboard: the field's own text for its content. */
export interface MenuClipboard {
  /** The selection as plain text, the way copying writes it. */
  text(): string
}

/** Runs commands one after another, each on the state the one before left, as a single change. */
function sequence(...cmds: Array<(s: EditorState) => Command | undefined>): Command {
  return (state, dispatch) => {
    let st = state
    const all = state.tr
    let did = false
    for (const pick of cmds) {
      const c = pick(st)
      if (!c) continue
      c(st, (tr: Transaction) => {
        for (const step of tr.steps) all.step(step)
        st = st.apply(tr)
        did = true
      })
    }
    if (!did) return false
    if (dispatch) dispatch(all.setSelection(Selection.fromJSON(all.doc, st.selection.toJSON())).scrollIntoView())
    return true
  }
}

/** Takes the block at the caret out of any lists, quotes and callouts around it, up to its table cell or the top. */
function unwrap(schema: Schema): Command {
  const n = schema.nodes
  return (state, dispatch) => {
    let st = state
    const all = state.tr
    for (let i = 0; i < 8; i++) {
      const $from = st.selection.$from
      let base = 0
      for (let d = $from.depth; d > 0; d--) {
        const role = $from.node(d).type.spec.tableRole
        if (role === "cell" || role === "header_cell") {
          base = d
          break
        }
      }
      if ($from.depth - 1 <= base) break
      const step = (c: Command) =>
        c(st, (tr) => {
          for (const s of tr.steps) all.step(s)
          st = st.apply(tr)
        })
      const listItem = n.list_item && step(liftListItem(n.list_item))
      const taskItem = !listItem && n.task_item && step(liftListItem(n.task_item))
      if (!listItem && !taskItem && !step(lift)) break
    }
    if (all.steps.length === 0) return false
    if (dispatch) dispatch(all.setSelection(Selection.fromJSON(all.doc, st.selection.toJSON())))
    return true
  }
}

/** The kinds a block can be turned into, for this schema. */
function kinds(schema: Schema): Array<{ label: string; icon: string; into: Command }> {
  const n = schema.nodes
  const out: Array<{ label: string; icon: string; into: Command }> = [
    { label: "Text", icon: "file-text", into: setBlockType(n.paragraph!) },
  ]
  if (n.heading)
    for (const level of [1, 2, 3]) out.push({ label: `Heading ${level}`, icon: "hash", into: setBlockType(n.heading, { level }) })
  if (n.bullet_list) out.push({ label: "Bulleted list", icon: "list", into: wrapInList(n.bullet_list) })
  if (n.ordered_list) out.push({ label: "Numbered list", icon: "list", into: wrapInList(n.ordered_list) })
  if (n.task_list) out.push({ label: "To-do list", icon: "circle-check", into: wrapInList(n.task_list) })
  if (n.blockquote) out.push({ label: "Quote", icon: "message-square", into: wrapIn(n.blockquote) })
  if (n.callout) {
    out.push({ label: "Callout", icon: "info", into: wrapIn(n.callout, { tone: "info" }) })
    out.push({ label: "Warning", icon: "triangle-alert", into: wrapIn(n.callout, { tone: "warning" }) })
  }
  if (n.code_block) out.push({ label: "Code", icon: "code", into: setBlockType(n.code_block) })
  return out
}

/** Turns the block at the caret into another kind: first out of what wraps it, then into the new kind. */
export function turnInto(schema: Schema, into: Command): Command {
  const para = schema.nodes.paragraph!
  return sequence(
    () => unwrap(schema),
    (s) => (s.selection.$from.parent.type !== para ? setBlockType(para) : undefined),
    () => into,
  )
}

/** Moves the caret to where the menu was opened, unless that is inside the selection, so the menu acts there. */
export function selectAt(view: EditorView, at: { x: number; y: number }): void {
  const sel = view.state.selection
  if (sel instanceof CellSelection) {
    // A right-click on one of the selected cells keeps them; elsewhere it goes to that cell.
    const el = view.dom.ownerDocument.elementFromPoint(at.x, at.y)
    if (el?.closest(".selectedCell")) return
  }
  const hit = view.posAtCoords({ left: at.x, top: at.y })
  if (!hit) return
  if (!sel.empty && !(sel instanceof CellSelection) && hit.pos >= sel.from && hit.pos <= sel.to) return
  const $pos = view.state.doc.resolve(hit.pos)
  const next = $pos.parent.inlineContent ? TextSelection.create(view.state.doc, hit.pos) : Selection.near($pos)
  if (!next.eq(sel)) view.dispatch(view.state.tr.setSelection(next))
}

const markActive = (state: EditorState, type: MarkType) => {
  const { from, $from, to, empty } = state.selection
  return empty ? !!type.isInSet(state.storedMarks || $from.marks()) : state.doc.rangeHasMark(from, to, type)
}

/** The menu for the field's state now. */
export function fieldMenu(view: EditorView, clip: MenuClipboard, opts: { formatting: boolean }): FieldMenuItem[] {
  const state = view.state
  const schema = state.schema
  const editable = view.editable
  const hasSel = !state.selection.empty
  const run = (c: Command) => () => {
    view.focus()
    c(view.state, view.dispatch, view)
  }
  const doc = view.dom.ownerDocument
  // The browser's own copy and cut go through the field's clipboard handlers, so rich content stays rich; where the
  // browser refuses them outside a key press, the text goes by the clipboard API.
  const copy = () => {
    view.focus()
    let ok = false
    try {
      ok = doc.execCommand("copy")
    } catch {}
    if (!ok) void navigator.clipboard?.writeText(clip.text()).catch(() => {})
  }
  const cut = () => {
    view.focus()
    let ok = false
    try {
      ok = doc.execCommand("cut")
    } catch {}
    if (!ok) {
      const text = clip.text()
      void navigator.clipboard?.writeText(text).catch(() => {})
      view.dispatch(view.state.tr.deleteSelection().scrollIntoView())
    }
  }
  const paste = async () => {
    view.focus()
    const cb = navigator.clipboard
    if (!cb) return
    try {
      if (cb.read) {
        for (const item of await cb.read()) {
          if (item.types.includes("text/html")) {
            const html = await (await item.getType("text/html")).text()
            if (view.pasteHTML(html)) return
          }
          if (item.types.includes("text/plain")) {
            view.pasteText(await (await item.getType("text/plain")).text())
            return
          }
        }
        return
      }
      view.pasteText(await cb.readText())
    } catch {
      try {
        view.pasteText(await cb.readText())
      } catch {}
    }
  }

  const out: FieldMenuItem[] = [
    { label: "Cut", icon: "x", disabled: !hasSel || !editable, run: cut },
    { label: "Copy", icon: "copy", disabled: !hasSel, run: copy },
    { label: "Paste", icon: "clipboard", disabled: !editable || !navigator.clipboard, run: () => void paste() },
    { label: "Select all", icon: "layers", run: run(selectAll) },
  ]
  if (!editable || !opts.formatting) return out

  const m = schema.marks
  if (hasSel) {
    const mark = (label: string, type: MarkType | undefined, icon: string): FieldMenuItem[] =>
      type ? [{ label: markActive(state, type) ? `Remove ${label.toLowerCase()}` : label, icon, run: run(toggleMark(type)) }] : []
    out.push({
      label: "Format",
      icon: "edit",
      items: [
        ...mark("Bold", m.strong, "edit"),
        ...mark("Italic", m.em, "edit"),
        ...mark("Strikethrough", m.strike, "minus"),
        ...mark("Code", m.code, "code"),
        {
          label: "Clear formatting",
          icon: "rotate-ccw",
          run: () => {
            view.focus()
            const { from, to } = view.state.selection
            view.dispatch(view.state.tr.removeMark(from, to).scrollIntoView())
          },
        },
      ],
    })
  }
  if (state.selection.$from.parent.isTextblock && !(state.selection instanceof CellSelection)) {
    out.push({
      label: "Turn into",
      icon: "refresh",
      items: kinds(schema).map((k) => ({ label: k.label, icon: k.icon, run: run(turnInto(schema, k.into)) })),
    })
  }
  const table = tableCommands(state)
  if (table.length) {
    out.push({
      label: "Table",
      icon: "grid",
      items: table.map((t) => ({ label: t.label, icon: t.danger ? "trash" : "plus", danger: t.danger, run: run(t.run) })),
    })
  }
  return out
}
