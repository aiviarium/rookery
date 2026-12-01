// The blocks feature's behaviour: to-dos with a checkbox (a click, a tap, or Mod-Enter ticks one), tables you move
// through with Tab, which scroll sideways when they are wider than the field, and the commands that make each block.

import { setBlockType, wrapIn } from "prosemirror-commands"
import { keymap } from "prosemirror-keymap"
import type { Node, Schema } from "prosemirror-model"
import { liftListItem, sinkListItem, splitListItem, wrapInList } from "prosemirror-schema-list"
import { type Command, type EditorState, type Plugin, TextSelection } from "prosemirror-state"
import { goToNextCell, TableView, tableEditing } from "prosemirror-tables"
import type { EditorView, NodeView } from "prosemirror-view"
import { toggleHeading } from "./formatting"
import { safeImageSrc } from "./schema"

/** An image to put in a field. */
export interface ImageChoice {
  src: string
  alt?: string
  /** The blob's URI (blob://<id>) when the image is a blob the hub keeps. */
  blob?: string
}

/** Where a field's "Image" block gets an image: an address someone types, or a file they upload. */
export interface ImageSource {
  pick(): Promise<ImageChoice | undefined>
}

/** Ticks or unticks the to-do at the caret. */
export const toggleTask: Command = (state, dispatch) => {
  const type = state.schema.nodes.task_item
  if (!type) return false
  const { $from } = state.selection
  for (let d = $from.depth; d > 0; d--) {
    const n = $from.node(d)
    if (n.type === type) {
      dispatch?.(state.tr.setNodeMarkup($from.before(d), undefined, { ...n.attrs, checked: !n.attrs.checked }))
      return true
    }
  }
  return false
}

/** A to-do: its checkbox, which isn't text, then its content. */
class TaskView implements NodeView {
  dom: HTMLLIElement
  contentDOM: HTMLDivElement
  private box: HTMLInputElement

  constructor(
    private node: Node,
    view: EditorView,
    getPos: () => number | undefined,
  ) {
    const doc = view.dom.ownerDocument
    this.dom = doc.createElement("li")
    this.dom.className = "rk-task"
    const hit = doc.createElement("label")
    hit.className = "rk-task__box"
    hit.contentEditable = "false"
    this.box = doc.createElement("input")
    this.box.type = "checkbox"
    this.box.setAttribute("aria-label", "Done")
    // The field keeps the focus and the caret; the click ticks the box through a transaction.
    hit.addEventListener("mousedown", (ev) => ev.preventDefault())
    this.box.addEventListener("click", (ev) => {
      ev.preventDefault()
      const pos = getPos()
      if (pos === undefined || !view.editable) return
      view.dispatch(view.state.tr.setNodeMarkup(pos, undefined, { ...this.node.attrs, checked: !this.node.attrs.checked }))
    })
    hit.append(this.box)
    this.contentDOM = doc.createElement("div")
    this.contentDOM.className = "rk-task__body"
    this.dom.append(hit, this.contentDOM)
    this.sync()
  }

  private sync() {
    this.box.checked = !!this.node.attrs.checked
    this.dom.dataset.task = this.node.attrs.checked ? "done" : "open"
  }

  update(node: Node) {
    if (node.type !== this.node.type) return false
    this.node = node
    this.sync()
    return true
  }

  ignoreMutation(m: MutationRecord | { type: "selection"; target: globalThis.Node }) {
    return m.type !== "selection" && !this.contentDOM.contains(m.target)
  }

  stopEvent(ev: Event) {
    return ev.target === this.box
  }
}

/** Node views for the blocks: to-dos, and tables in a box that scrolls sideways. */
export function blockViews(schema: Schema) {
  return {
    ...(schema.nodes.task_item
      ? { task_item: (node: Node, view: EditorView, getPos: () => number | undefined) => new TaskView(node, view, getPos) }
      : {}),
    ...(schema.nodes.table ? { table: (node: Node) => new TableView(node, 120) } : {}),
  }
}

/** Keys and table editing for a schema with blocks. */
export function blockPlugins(schema: Schema): Plugin[] {
  const task = schema.nodes.task_item!
  return [
    tableEditing(),
    keymap({
      Enter: splitListItem(task, { checked: false }),
      Tab: (s, d) => sinkListItem(task)(s, d) || goToNextCell(1)(s, d),
      "Shift-Tab": (s, d) => liftListItem(task)(s, d) || goToNextCell(-1)(s, d),
      "Mod-Enter": toggleTask,
    }),
  ]
}

/** Replaces the empty textblock at the caret with `node`, or puts it after the caret's block, and goes into it. */
function insertBlock(state: EditorState, node: Node, dispatch?: (tr: import("prosemirror-state").Transaction) => void): boolean {
  const { $from } = state.selection
  const depth = $from.depth
  const empty = $from.parent.isTextblock && $from.parent.content.size === 0
  const at = empty ? $from.before(depth) : $from.after(depth)
  if (!dispatch) return true
  const tr = empty ? state.tr.replaceWith(at, $from.after(depth), node) : state.tr.insert(at, node)
  // The caret goes to the first place inside the new block that takes text, or after it.
  let target = at + node.nodeSize
  tr.doc.nodesBetween(at, at + node.nodeSize, (n, pos) => {
    if (target !== at + node.nodeSize) return false
    if (n.isTextblock) target = pos + 1
    return true
  })
  if (target === at + node.nodeSize && !tr.doc.resolve(Math.min(target, tr.doc.content.size)).parent.inlineContent) {
    // An atom such as a rule or an image: a paragraph after it to go on typing in.
    if (!tr.doc.nodeAt(target) || !tr.doc.nodeAt(target)!.isTextblock) tr.insert(target, state.schema.nodes.paragraph!.create())
    target += 1
  }
  dispatch(tr.setSelection(TextSelection.create(tr.doc, target)).scrollIntoView())
  return true
}

/** A table of `rows` rows, the first a header, and `cols` columns. */
export function newTable(schema: Schema, rows = 3, cols = 3): Node {
  const n = schema.nodes
  const cell = (type: typeof n.table_cell) => type!.create(null, n.paragraph!.create())
  return n.table!.create(null, [
    n.table_row!.create(
      null,
      Array.from({ length: cols }, () => cell(n.table_header)),
    ),
    ...Array.from({ length: rows - 1 }, () =>
      n.table_row!.create(
        null,
        Array.from({ length: cols }, () => cell(n.table_cell)),
      ),
    ),
  ])
}

/** What each block in the menu does. */
export interface BlockCommand {
  key: string
  label: string
  glyph: string
  /** Other words it is found by. */
  words: string[]
  run(view: EditorView): void | Promise<void>
}

/** The menu's blocks for a schema; the blocks feature adds its own, and Image only with an image source. */
export function blockCommands(schema: Schema, images?: ImageSource): BlockCommand[] {
  const n = schema.nodes
  const cmd = (c: Command) => (view: EditorView) => {
    c(view.state, view.dispatch)
  }
  const out: BlockCommand[] = [
    { key: "text", label: "Text", glyph: "¶", words: ["paragraph", "plain"], run: cmd(setBlockType(n.paragraph!)) },
  ]
  if (n.heading)
    for (const l of [1, 2, 3])
      out.push({
        key: `h${l}`,
        label: `Heading ${l}`,
        glyph: `H${l}`,
        words: ["title", `h${l}`],
        run: cmd(toggleHeading(schema, l)),
      })
  if (n.bullet_list)
    out.push({
      key: "bullets",
      label: "Bulleted list",
      glyph: "•",
      words: ["ul", "unordered", "bullet"],
      run: cmd(wrapInList(n.bullet_list)),
    })
  if (n.ordered_list)
    out.push({
      key: "numbers",
      label: "Numbered list",
      glyph: "1.",
      words: ["ol", "ordered"],
      run: cmd(wrapInList(n.ordered_list)),
    })
  if (n.task_list)
    out.push({
      key: "todo",
      label: "To-do list",
      glyph: "☐",
      words: ["task", "checkbox", "check"],
      run: cmd(wrapInList(n.task_list)),
    })
  if (n.blockquote) out.push({ key: "quote", label: "Quote", glyph: "“", words: ["blockquote"], run: cmd(wrapIn(n.blockquote)) })
  if (n.callout) {
    out.push({
      key: "callout",
      label: "Callout",
      glyph: "i",
      words: ["note", "info", "aside"],
      run: cmd(wrapIn(n.callout, { tone: "info" })),
    })
    out.push({
      key: "warning",
      label: "Warning",
      glyph: "!",
      words: ["callout", "caution", "alert"],
      run: cmd(wrapIn(n.callout, { tone: "warning" })),
    })
  }
  if (n.code_block)
    out.push({
      key: "code",
      label: "Code",
      glyph: "</>",
      words: ["code block", "pre", "snippet"],
      run: cmd(setBlockType(n.code_block)),
    })
  if (n.table)
    out.push({
      key: "table",
      label: "Table",
      glyph: "▦",
      words: ["grid", "columns"],
      run: (v) => void insertBlock(v.state, newTable(schema), v.dispatch),
    })
  if (n.horizontal_rule)
    out.push({
      key: "divider",
      label: "Divider",
      glyph: "—",
      words: ["rule", "hr", "line", "separator"],
      run: (v) => void insertBlock(v.state, n.horizontal_rule!.create(), v.dispatch),
    })
  if (n.image && images)
    out.push({
      key: "image",
      label: "Image",
      glyph: "▣",
      words: ["picture", "photo", "img"],
      async run(v) {
        const got = await images.pick()
        if (!got?.src || !safeImageSrc(got.src)) return v.focus()
        insertBlock(v.state, n.image!.create({ src: got.src, alt: got.alt ?? "", blob: got.blob ?? null }), v.dispatch)
        v.focus()
      },
    })
  return out
}

/** The commands whose label or words start with the query's words. */
export function matchCommands(cmds: BlockCommand[], query: string): BlockCommand[] {
  const q = query.trim().toLowerCase()
  if (!q) return cmds
  const hay = (c: BlockCommand) => [c.label.toLowerCase(), c.key, ...c.words]
  return cmds.filter((c) => hay(c).some((h) => h.startsWith(q) || h.split(/\s+/).some((w) => w.startsWith(q))))
}
