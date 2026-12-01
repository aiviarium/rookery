// The blocks feature's behaviour: to-dos with a checkbox (a click, a tap, or Mod-Enter ticks one), tables you move
// through with Tab, which scroll sideways when they are wider than the field, and the commands that make each block.

import { setBlockType, wrapIn } from "prosemirror-commands"
import { keymap } from "prosemirror-keymap"
import type { Node, Schema } from "prosemirror-model"
import { liftListItem, sinkListItem, splitListItem, wrapInList } from "prosemirror-schema-list"
import { type Command, type EditorState, Plugin, TextSelection } from "prosemirror-state"
import { goToNextCell } from "prosemirror-tables"
import type { EditorView, NodeView } from "prosemirror-view"
import { toggleHeading } from "./formatting"
import { safeImageSrc } from "./schema"
import { nextCellOrRow, tablePlugins } from "./tables"

/** An image to put in a field. */
export interface ImageChoice {
  src: string
  alt?: string
  /** The blob's URI (blob://<id>) when the image is a blob the hub keeps. */
  blob?: string
}

/** Where a field's images come from, and how a kept one is drawn. */
export interface ImageSource {
  /** An image by its address, which the person types. */
  pick(): Promise<ImageChoice | undefined>
  /** Keeps a file the person chose, pasted or dropped, and says how to refer to it; without it, images are by address. */
  upload?(file: File): Promise<ImageChoice | undefined>
  /** A URL to draw a kept image (its blob URI) from, when its address is not one the browser can load. */
  resolve?(blob: string): Promise<string | undefined>
}

/** The image files among a paste's or a drop's. */
export const imageFiles = (files: FileList | null | undefined): File[] =>
  [...(files ?? [])].filter((f) => f.type.startsWith("image/"))

/** Asks for image files with the browser's chooser; resolves with none when it is cancelled. */
export function chooseImages(doc: Document): Promise<File[]> {
  return new Promise((done) => {
    const input = doc.createElement("input")
    input.type = "file"
    input.accept = "image/png,image/jpeg,image/webp,image/gif"
    input.multiple = true
    input.addEventListener("change", () => done(imageFiles(input.files)), { once: true })
    input.addEventListener("cancel", () => done([]), { once: true })
    input.click()
  })
}

/** Uploads files and puts their images in at the caret, one after another. */
async function insertUploads(view: EditorView, images: ImageSource, files: File[]) {
  const type = view.state.schema.nodes.image
  if (!type || !images.upload) return
  for (const f of files) {
    const got = await images.upload(f).catch(() => undefined)
    if (!got?.src || view.isDestroyed) continue
    insertBlock(view.state, type.create({ src: got.src, alt: got.alt ?? "", blob: got.blob ?? null }), view.dispatch)
  }
  if (!view.isDestroyed) view.focus()
}

/** Pasted or dropped image files become images, through the source's upload. */
export function imageUploads(images: ImageSource): Plugin {
  return new Plugin({
    props: {
      handlePaste(view, ev) {
        const files = imageFiles(ev.clipboardData?.files)
        if (!files.length || !view.editable) return false
        void insertUploads(view, images, files)
        return true
      },
      handleDrop(view, ev) {
        const files = imageFiles((ev as DragEvent).dataTransfer?.files)
        if (!files.length || !view.editable) return false
        const at = view.posAtCoords({ left: (ev as DragEvent).clientX, top: (ev as DragEvent).clientY })
        if (at) view.dispatch(view.state.tr.setSelection(TextSelection.near(view.state.doc.resolve(at.pos))))
        void insertUploads(view, images, files)
        return true
      },
    },
  })
}

/** An image: from its address, or for a kept image, from the URL its source resolves. */
class ImageView implements NodeView {
  dom: HTMLElement
  private img: HTMLImageElement
  private shown = ""

  constructor(
    private node: Node,
    private images?: ImageSource,
  ) {
    this.dom = document.createElement("figure")
    this.dom.className = "rk-image"
    this.img = document.createElement("img")
    this.dom.append(this.img)
    this.draw()
  }

  private draw() {
    const { src, alt, title, blob } = this.node.attrs
    this.img.alt = alt ?? ""
    if (title) this.img.title = title
    else this.img.removeAttribute("title")
    const key = `${blob ?? ""} ${src}`
    if (key === this.shown) return
    this.shown = key
    if (blob && this.images?.resolve) {
      this.img.removeAttribute("src")
      this.dom.dataset.loading = ""
      void this.images.resolve(blob).then((url) => {
        if (this.shown !== key) return
        delete this.dom.dataset.loading
        if (url) this.img.src = url
        else this.dom.dataset.missing = ""
      })
    } else if (safeImageSrc(src)) this.img.src = src
  }

  update(node: Node) {
    if (node.type !== this.node.type) return false
    this.node = node
    this.draw()
    return true
  }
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
export function blockViews(schema: Schema, images?: ImageSource) {
  return {
    ...(schema.nodes.image ? { image: (node: Node) => new ImageView(node, images) } : {}),
    ...(schema.nodes.task_item
      ? { task_item: (node: Node, view: EditorView, getPos: () => number | undefined) => new TaskView(node, view, getPos) }
      : {}),
  }
}

/** Keys and table editing for a schema with blocks. */
export function blockPlugins(schema: Schema): Plugin[] {
  const task = schema.nodes.task_item!
  return [
    // Column resizing draws the table (its wrapper scrolls sideways), so there is no table node view here.
    ...(schema.nodes.table ? tablePlugins() : []),
    keymap({
      Enter: splitListItem(task, { checked: false }),
      Tab: (s, d, v) => sinkListItem(task)(s, d) || nextCellOrRow(s, d, v),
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
  if (n.image && images) {
    const byAddress = async (v: EditorView) => {
      const got = await images.pick()
      if (!got?.src || !safeImageSrc(got.src)) return v.focus()
      insertBlock(v.state, n.image!.create({ src: got.src, alt: got.alt ?? "", blob: got.blob ?? null }), v.dispatch)
      v.focus()
    }
    if (images.upload) {
      out.push({
        key: "image",
        label: "Image",
        glyph: "▣",
        words: ["picture", "photo", "img", "upload", "file"],
        async run(v) {
          const files = await chooseImages(v.dom.ownerDocument)
          if (files.length) await insertUploads(v, images, files)
          else v.focus()
        },
      })
      out.push({
        key: "image-url",
        label: "Image from address",
        glyph: "▣",
        words: ["picture", "photo", "img", "url", "link"],
        run: byAddress,
      })
    } else out.push({ key: "image", label: "Image", glyph: "▣", words: ["picture", "photo", "img"], run: byAddress })
  }
  return out
}

/** The commands whose label or words start with the query's words. */
export function matchCommands(cmds: BlockCommand[], query: string): BlockCommand[] {
  const q = query.trim().toLowerCase()
  if (!q) return cmds
  const hay = (c: BlockCommand) => [c.label.toLowerCase(), c.key, ...c.words]
  return cmds.filter((c) => hay(c).some((h) => h.startsWith(q) || h.split(/\s+/).some((w) => w.startsWith(q))))
}
