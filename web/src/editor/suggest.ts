// A picker that opens on a trigger character typed at the start of a word, such as "@" for people or "/" for
// blocks: it lists what matches the text typed after it, and picking an item replaces that text. The keys work
// as in a combobox (arrows, Enter or Tab, Escape), a tap or click picks, and on a phone the list is a sheet at
// the bottom of the screen, above the keyboard. Mentions and the block menu are both built on it.

import { closeHistory } from "prosemirror-history"
import { type EditorState, Plugin, PluginKey } from "prosemirror-state"
import type { EditorView } from "prosemirror-view"

export interface SuggestItem {
  /** Unique in the list. */
  key: string
  label: string
  detail?: string
  /** A short glyph drawn before the label, such as "H1". */
  glyph?: string
  /** A picture's URL, loaded when the item is drawn; initials stand in until then, and when there is none. */
  picture?: () => Promise<string | undefined>
}

export interface SuggestRange {
  from: number
  to: number
}

export interface SuggestConfig<I extends SuggestItem> {
  /** The character that opens it. */
  char: string
  /** The list's accessible name, such as "People". */
  name: string
  /** What matches the text typed after the character. */
  items(query: string): I[] | Promise<I[]>
  /** Replaces the range (the character and the query) with the item. */
  pick(view: EditorView, item: I, range: SuggestRange): void
  /** Shown when nothing matches. */
  empty?: (query: string) => string
  /** The longest query it follows, in characters. */
  maxQuery?: number
  /** Whether the query may hold spaces (a block menu's "bullet list"). */
  spaces?: boolean
  /** Hide the list, and leave the keys to the field, while nothing matches (a "/" in "and/or"). */
  hideEmpty?: boolean
}

interface State {
  active: boolean
  range: SuggestRange
  query: string
  /** Where a dismissed trigger was, so it stays closed until the caret leaves it. */
  dismissed?: number
}

const closed: State = { active: false, range: { from: 0, to: 0 }, query: "" }

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")

let ids = 0

/** Whether the screen is a phone's: the list becomes a sheet at the bottom. */
export const phoneScreen = () => typeof matchMedia === "function" && matchMedia("(max-width: 640px), (pointer: coarse)").matches

/** The trigger and query before the caret, when there is one. */
function match(state: EditorState, char: string, max: number, spaces: boolean): Omit<State, "active" | "dismissed"> | undefined {
  const { selection } = state
  if (!selection.empty) return undefined
  const $from = selection.$from
  if (!$from.parent.isTextblock || $from.parent.type.spec.code) return undefined
  if ($from.marks().some((m) => m.type.spec.code)) return undefined
  const before = $from.parent.textBetween(Math.max(0, $from.parentOffset - max - 1), $from.parentOffset, undefined, "￼")
  const body = spaces ? `[^${escapeRe(char)}\\n￼]` : `[^\\s${escapeRe(char)}￼]`
  const m = new RegExp(`(?:^|[\\s(])${escapeRe(char)}(${body}{0,${max}})$`).exec(before)
  if (!m) return undefined
  const query = m[1]!
  if (spaces && /^\s|\s{2}/.test(query)) return undefined
  return { range: { from: $from.pos - query.length - char.length, to: $from.pos }, query }
}

/** The picker as a plugin. */
export function suggest<I extends SuggestItem>(config: SuggestConfig<I>): Plugin<State> {
  const key = new PluginKey<State>(`suggest${config.char}`)
  const max = config.maxQuery ?? 32
  const listId = `rk-suggest-${++ids}`
  // The view's part, which the key handler drives.
  let ui: PickerView<I> | undefined

  return new Plugin<State>({
    key,
    state: {
      init: () => closed,
      apply(tr, prev, _old, state) {
        const meta = tr.getMeta(key) as { dismiss?: boolean } | undefined
        const m = match(state, config.char, max, !!config.spaces)
        if (!m) return closed
        if (meta?.dismiss) return { ...closed, dismissed: m.range.from }
        if (prev.dismissed === m.range.from) return { ...closed, dismissed: prev.dismissed }
        return { active: true, ...m }
      },
    },
    props: {
      handleKeyDown(view, ev) {
        const s = key.getState(view.state)
        if (!s?.active || !ui?.shown || ev.isComposing) return false
        if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
          ui.move(ev.key === "ArrowDown" ? 1 : -1)
          return true
        }
        if (ev.key === "Escape") {
          view.dispatch(view.state.tr.setMeta(key, { dismiss: true }))
          return true
        }
        if ((ev.key === "Enter" || ev.key === "Tab") && !ev.shiftKey) return ui.pickSelected()
        return false
      },
      attributes(state): Record<string, string> {
        const s = key.getState(state)
        return s?.active ? { "aria-expanded": "true", "aria-controls": listId, "aria-autocomplete": "list" } : {}
      },
    },
    view(view) {
      ui = new PickerView(view, key, config, listId)
      return {
        update: () => ui?.update(),
        destroy: () => {
          ui?.destroy()
          ui = undefined
        },
      }
    },
  })
}

class PickerView<I extends SuggestItem> {
  readonly el: HTMLDivElement
  private items: I[] = []
  private selected = 0
  private query: string | undefined
  private loading = false
  private seq = 0
  /** The search an Enter or Tab came during, whose first match is picked when it is back. */
  private pickWhenLoaded: number | undefined
  private readonly onViewport = () => this.place()

  constructor(
    private readonly view: EditorView,
    private readonly key: PluginKey<State>,
    private readonly config: SuggestConfig<I>,
    private readonly listId: string,
  ) {
    const doc = view.dom.ownerDocument
    this.el = doc.createElement("div")
    this.el.className = "rk-suggest"
    this.el.id = listId
    this.el.setAttribute("role", "listbox")
    this.el.setAttribute("aria-label", config.name)
    this.el.hidden = true
    // Keep the focus, and the keyboard on a phone, in the field while a finger or the mouse is on the list.
    this.el.addEventListener("pointerdown", (ev) => ev.preventDefault())
    this.el.addEventListener("mousedown", (ev) => ev.preventDefault())
    // Inside the nearest .sp-ui, so the kit's tokens reach it; fixed, so no scrolling box clips it.
    ;(view.dom.closest(".sp-ui") ?? doc.body).append(this.el)
    doc.defaultView?.visualViewport?.addEventListener("resize", this.onViewport)
    doc.defaultView?.visualViewport?.addEventListener("scroll", this.onViewport)
  }

  /** Whether the list is on screen and takes the keys. */
  get shown(): boolean {
    return !this.el.hidden
  }

  private get state(): State {
    return this.key.getState(this.view.state) ?? closed
  }

  update() {
    const s = this.state
    if (!s.active || !this.view.editable) return this.hide()
    if (s.query !== this.query) {
      this.query = s.query
      this.load(s.query)
    }
    this.el.hidden = this.hiddenEmpty()
    this.place()
  }

  private hiddenEmpty(): boolean {
    return !!this.config.hideEmpty && !this.loading && !this.items.length
  }

  private load(query: string) {
    const mine = ++this.seq
    const done = (items: I[]) => {
      if (mine !== this.seq) return
      const pickFirst = this.pickWhenLoaded === mine
      this.pickWhenLoaded = undefined
      this.loading = false
      this.el.removeAttribute("aria-busy")
      this.items = items
      this.selected = 0
      this.render()
      if (this.state.active) this.el.hidden = this.hiddenEmpty()
      this.place()
      if (pickFirst && items[0]) this.pick(items[0])
    }
    let got: I[] | Promise<I[]>
    try {
      got = this.config.items(query)
    } catch {
      got = []
    }
    // A list the source has at hand is drawn at once; one it fetches says it is searching meanwhile.
    if (Array.isArray(got)) return done(got)
    this.loading = true
    this.el.setAttribute("aria-busy", "true")
    this.render()
    got.then(done, () => done([]))
  }

  move(by: number) {
    if (!this.items.length) return
    this.selected = (this.selected + by + this.items.length) % this.items.length
    this.render()
  }

  /** Picks the selected item; while a search is out, waits for it and picks its first match, so the key never
   * reaches the field as a new line. */
  pickSelected(): boolean {
    if (this.loading) {
      this.pickWhenLoaded = this.seq
      return true
    }
    const item = this.items[this.selected]
    if (!item) return false
    this.pick(item)
    return true
  }

  private pick(item: I) {
    const s = this.state
    if (!s.active) return
    // A pick is an undo step of its own, apart from the typing before and after it.
    this.view.dispatch(closeHistory(this.view.state.tr))
    this.config.pick(this.view, item, s.range)
    this.view.dispatch(closeHistory(this.view.state.tr))
    this.view.focus()
  }

  private render() {
    const doc = this.el.ownerDocument
    this.el.replaceChildren()
    const sheet = phoneScreen()
    this.el.classList.toggle("rk-suggest--sheet", sheet)
    if (sheet) {
      const head = doc.createElement("div")
      head.className = "rk-suggest__head"
      head.textContent = this.config.name
      head.setAttribute("aria-hidden", "true")
      this.el.append(head)
    }
    if (!this.items.length) {
      const note = doc.createElement("div")
      note.className = "rk-suggest__note"
      note.setAttribute("role", "status")
      note.textContent = this.loading ? "Searching…" : (this.config.empty?.(this.query ?? "") ?? "Nothing matches")
      this.el.append(note)
      this.view.dom.removeAttribute("aria-activedescendant")
      return
    }
    this.items.forEach((item, i) => {
      const row = doc.createElement("div")
      row.className = "rk-suggest__item"
      row.id = `${this.listId}-${i}`
      row.setAttribute("role", "option")
      row.setAttribute("aria-selected", String(i === this.selected))
      row.dataset.key = item.key
      if (item.picture || !item.glyph) row.append(picture(doc, item))
      else {
        const g = doc.createElement("span")
        g.className = "rk-suggest__glyph"
        g.textContent = item.glyph
        g.setAttribute("aria-hidden", "true")
        row.append(g)
      }
      const text = doc.createElement("span")
      text.className = "rk-suggest__text"
      const label = doc.createElement("span")
      label.className = "rk-suggest__label"
      label.textContent = item.label
      text.append(label)
      if (item.detail) {
        const d = doc.createElement("span")
        d.className = "rk-suggest__detail"
        d.textContent = item.detail
        text.append(d)
      }
      row.append(text)
      row.addEventListener("click", () => this.pick(item))
      row.addEventListener("pointermove", (ev) => {
        if (ev.pointerType !== "mouse" || this.selected === i) return
        this.selected = i
        for (const r of this.el.querySelectorAll("[role=option]")) r.setAttribute("aria-selected", String(r === row))
        this.view.dom.setAttribute("aria-activedescendant", row.id)
      })
      this.el.append(row)
    })
    const current = this.el.querySelector<HTMLElement>(`#${this.listId}-${this.selected}`)
    if (current) {
      this.view.dom.setAttribute("aria-activedescendant", current.id)
      current.scrollIntoView?.({ block: "nearest" })
    }
  }

  /** Below the trigger, or above it when there is no room; a sheet sits on the keyboard's top edge. */
  private place() {
    if (this.el.hidden) return
    const win = this.el.ownerDocument.defaultView!
    const vv = win.visualViewport
    if (this.el.classList.contains("rk-suggest--sheet")) {
      const bottom = vv ? Math.max(0, win.innerHeight - (vv.height + vv.offsetTop)) : 0
      Object.assign(this.el.style, { left: "", top: "", bottom: `${bottom}px` })
      return
    }
    const s = this.state
    let at: { left: number; top: number; bottom: number }
    try {
      at = this.view.coordsAtPos(s.range.from)
    } catch {
      return
    }
    const h = this.el.offsetHeight
    const w = this.el.offsetWidth
    const below = at.bottom + 4
    const top = below + h > win.innerHeight && at.top - h - 4 > 0 ? at.top - h - 4 : below
    const left = Math.max(8, Math.min(at.left, win.innerWidth - w - 8))
    Object.assign(this.el.style, { left: `${left}px`, top: `${top}px`, bottom: "" })
  }

  private hide() {
    if (this.el.hidden && this.query === undefined) return
    this.el.hidden = true
    this.query = undefined
    this.items = []
    this.loading = false
    this.pickWhenLoaded = undefined
    this.el.removeAttribute("aria-busy")
    this.seq++
    this.view.dom.removeAttribute("aria-activedescendant")
  }

  destroy() {
    const win = this.el.ownerDocument.defaultView
    win?.visualViewport?.removeEventListener("resize", this.onViewport)
    win?.visualViewport?.removeEventListener("scroll", this.onViewport)
    this.el.remove()
  }
}

/** A round picture, or the label's initials until it loads and when there is none. */
function picture(doc: Document, item: SuggestItem): HTMLElement {
  const el = doc.createElement("span")
  el.className = "rk-suggest__picture"
  el.setAttribute("aria-hidden", "true")
  el.textContent = initials(item.label)
  void item.picture?.().then((url) => {
    if (!url) return
    const img = doc.createElement("img")
    img.alt = ""
    img.src = url
    el.replaceChildren(img)
  })
  return el
}

/** "Ada Lovelace" → "AL". */
export function initials(label: string): string {
  const words = label.trim().split(/\s+/).filter(Boolean)
  return ((words[0]?.[0] ?? "") + (words.length > 1 ? (words[words.length - 1]?.[0] ?? "") : "")).toUpperCase() || "?"
}
