// Moving blocks. A handle sits beside the block under the mouse, or beside the caret's block on a touch screen:
// drag it, with the mouse or a finger, to move the block between the others. From the keyboard, Mod-Shift-Up and
// Mod-Shift-Down move the caret's block, or its list item inside a list, one place up or down.

import type { Node } from "prosemirror-model"
import { type Command, NodeSelection, Plugin, type Selection, TextSelection, type Transaction } from "prosemirror-state"
import type { EditorView } from "prosemirror-view"

/** What a list holds: the items a move inside a list moves. */
const ITEMS = new Set(["list_item", "task_item"])

/** The selection for a node just put at `pos`: inside it at the same offset as before, or the node itself. */
function selectionAt(tr: Transaction, pos: number, node: Node, old: Selection, oldPos: number): Selection {
  const offset = old.from - oldPos
  if (old instanceof NodeSelection || offset <= 0 || offset >= node.nodeSize) {
    return node.type.spec.selectable === false ? TextSelection.near(tr.doc.resolve(pos + 1)) : NodeSelection.create(tr.doc, pos)
  }
  return TextSelection.near(tr.doc.resolve(pos + offset))
}

/** Moves the caret's list item, or its block, one place towards `dir` (-1 up, 1 down). */
export function moveBlock(dir: -1 | 1): Command {
  return (state, dispatch) => {
    const { $from } = state.selection
    // The innermost list item, or else the top-level block.
    let depth = 1
    for (let d = $from.depth; d > 0; d--) {
      if (ITEMS.has($from.node(d).type.name)) {
        depth = d
        break
      }
    }
    if (state.selection instanceof NodeSelection && $from.depth === 0) depth = 0
    const node = depth === 0 ? (state.selection as NodeSelection).node : $from.node(depth)
    const pos = depth === 0 ? $from.pos : $from.before(depth)
    const parent = depth === 0 ? state.doc : $from.node(depth - 1)
    const index = depth === 0 ? $from.index(0) : $from.index(depth - 1)
    const to = index + dir
    if (to < 0 || to >= parent.childCount) return false
    if (!dispatch) return true
    const other = parent.child(to)
    const tr = state.tr.delete(pos, pos + node.nodeSize)
    const at = dir < 0 ? pos - other.nodeSize : pos + other.nodeSize
    tr.insert(at, node)
    tr.setSelection(selectionAt(tr, at, node, state.selection, pos))
    dispatch(tr.scrollIntoView())
    return true
  }
}

/** The keys that move blocks. */
export const moveKeys: Record<string, Command> = {
  "Mod-Shift-ArrowUp": moveBlock(-1),
  "Mod-Shift-ArrowDown": moveBlock(1),
}

/** Moves the top-level block at index `from` to before the one at index `to` (the document's length: last). */
export function moveTopBlock(view: EditorView, from: number, to: number): boolean {
  const doc = view.state.doc
  if (to === from || to === from + 1 || from < 0 || from >= doc.childCount) return false
  let pos = 0
  for (let i = 0; i < from; i++) pos += doc.child(i).nodeSize
  let at = 0
  for (let i = 0; i < to; i++) at += doc.child(i).nodeSize
  const node = doc.child(from)
  const tr = view.state.tr.delete(pos, pos + node.nodeSize)
  const target = to > from ? at - node.nodeSize : at
  tr.insert(target, node)
  tr.setSelection(selectionAt(tr, target, node, view.state.selection, pos))
  view.dispatch(tr.scrollIntoView())
  return true
}

/** The handle, the line that shows where a dragged block will land, and the dragging. */
class DragView {
  private readonly handle: HTMLDivElement
  private readonly line: HTMLDivElement
  private readonly box: HTMLElement
  /** The top-level block the handle is beside. */
  private index = -1
  /** The hovered block, which wins over the caret's while the mouse is on the field. */
  private hover = -1
  private drag: { from: number; to: number; id: number } | undefined
  private scroller = 0
  private lastY = 0

  constructor(private readonly view: EditorView) {
    const doc = view.dom.ownerDocument
    this.box = view.dom.parentElement!
    this.box.classList.add("rk-drag-box")
    this.handle = doc.createElement("div")
    this.handle.className = "rk-drag-handle"
    this.handle.setAttribute("aria-hidden", "true")
    this.handle.title = "Drag to move (Ctrl+Shift+↑/↓)"
    this.handle.textContent = "⠿"
    this.handle.hidden = true
    this.line = doc.createElement("div")
    this.line.className = "rk-drag-line"
    this.line.hidden = true
    this.box.append(this.handle, this.line)
    view.dom.addEventListener("mousemove", this.onHover)
    this.box.addEventListener("mouseleave", this.onLeave)
    this.handle.addEventListener("pointerdown", this.onDown)
    // The field keeps the focus and the keyboard when the handle is pressed.
    this.handle.addEventListener("mousedown", (ev) => ev.preventDefault())
    // A finger on the handle drags the block rather than scrolling the page or taking the focus away.
    this.handle.addEventListener("touchstart", (ev) => ev.preventDefault(), { passive: false })
    this.update()
  }

  /** The top-level block at a point's height. */
  private blockAt(y: number): number {
    const doc = this.view.state.doc
    let pos = 0
    for (let i = 0; i < doc.childCount; i++) {
      const el = this.view.nodeDOM(pos) as HTMLElement | null
      const r = el?.getBoundingClientRect?.()
      if (r && y < r.bottom) return i
      pos += doc.child(i).nodeSize
    }
    return doc.childCount - 1
  }

  /** The DOM of the top-level block at `index`. */
  private blockDom(index: number): HTMLElement | null {
    const doc = this.view.state.doc
    if (index < 0 || index >= doc.childCount) return null
    let pos = 0
    for (let i = 0; i < index; i++) pos += doc.child(i).nodeSize
    return this.view.nodeDOM(pos) as HTMLElement | null
  }

  private readonly onHover = (ev: MouseEvent) => {
    if (this.drag) return
    this.hover = this.blockAt(ev.clientY)
    this.place()
  }

  private readonly onLeave = () => {
    if (this.drag) return
    this.hover = -1
    this.place()
  }

  update() {
    if (this.drag) return
    this.place()
  }

  /** Beside the hovered block, or the caret's while the field has the focus. */
  private place() {
    const v = this.view
    const doc = v.state.doc
    const caret = v.hasFocus() ? v.state.selection.$from.index(0) : -1
    const index = this.hover >= 0 ? this.hover : caret
    // One block alone has nowhere to go.
    if (!v.editable || index < 0 || doc.childCount < 2) {
      this.handle.hidden = true
      this.index = -1
      return
    }
    const el = this.blockDom(index)
    if (!el?.getBoundingClientRect) {
      this.handle.hidden = true
      return
    }
    this.index = index
    const r = el.getBoundingClientRect()
    const b = this.box.getBoundingClientRect()
    const field = v.dom.getBoundingClientRect()
    this.handle.hidden = false
    // Centred on the block's first line.
    const line = Number.parseFloat(getComputedStyle(el).lineHeight) || 18
    const h = this.handle.offsetHeight || 24
    this.handle.style.top = `${r.top - b.top + Math.min(r.height, line) / 2 - h / 2}px`
    this.handle.style.left = `${field.left - b.left + 2}px`
  }

  private readonly onDown = (ev: PointerEvent) => {
    if (this.index < 0 || !this.view.editable || (ev.pointerType === "mouse" && ev.button !== 0)) return
    ev.preventDefault()
    try {
      this.handle.setPointerCapture(ev.pointerId)
    } catch {
      // A pointer the browser doesn't track (a synthetic one) drags without capture.
    }
    this.drag = { from: this.index, to: this.index, id: ev.pointerId }
    this.lastY = ev.clientY
    this.box.classList.add("rk-dragging")
    this.handle.addEventListener("pointermove", this.onMove)
    this.handle.addEventListener("pointerup", this.onUp)
    this.handle.addEventListener("pointercancel", this.onCancel)
    this.handle.addEventListener("lostpointercapture", this.onCancel)
    this.view.dom.ownerDocument.addEventListener("keydown", this.onKey, true)
    this.scroller = requestAnimationFrame(this.edgeScroll)
  }

  /** The gap a point is nearest to: before block `i`, or the document's length for after the last. */
  private gapAt(y: number): number {
    const doc = this.view.state.doc
    let pos = 0
    for (let i = 0; i < doc.childCount; i++) {
      const el = this.view.nodeDOM(pos) as HTMLElement | null
      const r = el?.getBoundingClientRect?.()
      if (r && y < r.top + r.height / 2) return i
      pos += doc.child(i).nodeSize
    }
    return doc.childCount
  }

  private readonly onMove = (ev: PointerEvent) => {
    if (!this.drag || ev.pointerId !== this.drag.id) return
    this.lastY = ev.clientY
    this.track()
  }

  private track() {
    if (!this.drag) return
    const to = this.gapAt(this.lastY)
    this.drag.to = to
    const doc = this.view.state.doc
    const still = to === this.drag.from || to === this.drag.from + 1
    this.line.hidden = still
    if (still) return
    const b = this.box.getBoundingClientRect()
    const field = this.view.dom.getBoundingClientRect()
    const above = to > 0 ? this.blockDom(to - 1)?.getBoundingClientRect() : undefined
    const below = to < doc.childCount ? this.blockDom(to)?.getBoundingClientRect() : undefined
    const y = above && below ? (above.bottom + below.top) / 2 : above ? above.bottom + 2 : (below?.top ?? 0) - 2
    Object.assign(this.line.style, {
      top: `${y - b.top - 1}px`,
      left: `${field.left - b.left + 8}px`,
      width: `${field.width - 16}px`,
    })
  }

  /** Scrolls the page while a dragged block is held near the screen's top or bottom edge. */
  private readonly edgeScroll = () => {
    if (!this.drag) return
    const win = this.view.dom.ownerDocument.defaultView!
    const vv = win.visualViewport
    const top = vv?.offsetTop ?? 0
    const bottom = top + (vv?.height ?? win.innerHeight)
    const edge = 48
    const by = this.lastY < top + edge ? -8 : this.lastY > bottom - edge ? 8 : 0
    if (by) {
      win.scrollBy(0, by)
      this.track()
    }
    this.scroller = requestAnimationFrame(this.edgeScroll)
  }

  private readonly onUp = (ev: PointerEvent) => {
    if (!this.drag || ev.pointerId !== this.drag.id) return
    const { from, to } = this.drag
    this.end()
    if (moveTopBlock(this.view, from, to)) this.view.focus()
  }

  private readonly onCancel = () => this.end()

  private readonly onKey = (ev: KeyboardEvent) => {
    if (ev.key !== "Escape") return
    ev.preventDefault()
    ev.stopPropagation()
    this.end()
  }

  private end() {
    if (!this.drag) return
    this.drag = undefined
    cancelAnimationFrame(this.scroller)
    this.line.hidden = true
    this.box.classList.remove("rk-dragging")
    this.handle.removeEventListener("pointermove", this.onMove)
    this.handle.removeEventListener("pointerup", this.onUp)
    this.handle.removeEventListener("pointercancel", this.onCancel)
    this.handle.removeEventListener("lostpointercapture", this.onCancel)
    this.view.dom.ownerDocument.removeEventListener("keydown", this.onKey, true)
    this.hover = -1
    this.place()
  }

  destroy() {
    this.end()
    this.view.dom.removeEventListener("mousemove", this.onHover)
    this.box.removeEventListener("mouseleave", this.onLeave)
    this.box.classList.remove("rk-drag-box")
    this.handle.remove()
    this.line.remove()
  }
}

/** The drag handle as a plugin; the keys are in `moveKeys`. */
export function blockDrag(): Plugin {
  return new Plugin({
    view: (view) => new DragView(view),
    props: {
      attributes: { "data-drag": "" },
      // The handle follows the caret when the field gains or loses the focus.
      handleDOMEvents: {
        focus: (view) => {
          setTimeout(() => !view.isDestroyed && view.dispatch(view.state.tr.setMeta("rk-drag", true)))
          return false
        },
        blur: (view) => {
          setTimeout(() => !view.isDestroyed && view.dispatch(view.state.tr.setMeta("rk-drag", true)))
          return false
        },
      },
    },
  })
}
