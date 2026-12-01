// The text field at the editor's core: ProseMirror with history and the base keymap, and nothing that changes
// what typing, selecting, pasting or composing does. Every feature on top is a plugin the field can leave out.

import { baseKeymap } from "prosemirror-commands"
import { gapCursor } from "prosemirror-gapcursor"
import { history, redo, undo } from "prosemirror-history"
import { keymap } from "prosemirror-keymap"
import { type Node, type Schema, Slice } from "prosemirror-model"
import { EditorState, type Plugin, type Transaction } from "prosemirror-state"
import { EditorView } from "prosemirror-view"
import { blockPlugins, blockViews, type ImageSource, imageUploads } from "./blocks"
import { blockDrag, moveKeys } from "./drag"
import { formattingKeys } from "./formatting"
import { parseMarkdown, toMarkdown } from "./markdown"
import { type MentionSource, mentions } from "./mentions"
import { type FieldMenuItem, fieldMenu, selectAt } from "./menu"
import { placeholder } from "./placeholder"
import { docFromText, textOf } from "./plain"
import { buildSchema } from "./schema"
import { shortcuts } from "./shortcuts"
import { slashMenu } from "./slash"
import { installStyle } from "./style"

/** What a field offers beyond a plain multi-line text field. Each is off unless set. */
export interface Features {
  /** Headings, lists, quotes, code, and bold, italic, strike and links, with their keys. */
  formatting?: boolean
  /** Markdown shortcuts as you type, such as "# " and **bold**. Needs formatting. */
  shortcuts?: boolean
  /** The value is Markdown, and pasted plain text is read as Markdown. Needs formatting. */
  markdown?: boolean
  /** "@" mentions from the field's mention source. Markdown keeps who was mentioned; plain text keeps "@name". */
  mentions?: boolean
  /** Callouts, to-do lists, tables and images. Needs formatting; Markdown keeps them as GitHub writes them. */
  blocks?: boolean
  /** A "/" menu of the blocks the field can make. Needs formatting. */
  slash?: boolean
  /** A handle to drag blocks with, and Mod-Shift-Up/Down to move them. Needs formatting. */
  drag?: boolean
}

export interface FieldOptions {
  /** The text, or Markdown with the markdown feature. */
  value?: string
  /** Called with the new value after each change the person makes. */
  onChange?: (value: string) => void
  placeholder?: string
  /** The accessible name, when no element labels the field. */
  label?: string
  /** The id of the element that labels the field. */
  labelledBy?: string
  readOnly?: boolean
  /** On unless false. */
  spellcheck?: boolean
  features?: Features
  /** Who the mentions feature offers. */
  mentions?: MentionSource
  /**
   * Edit a shared Yjs document instead of a value of its own, through a binding the collab module makes
   * (CollabModule.bind): the content is the document's, `value` is not read, and undo takes back only this person's
   * changes. Without it the field is a field of its own, and Yjs is never loaded.
   */
  collab?: CollabBinding
  /** Where the "/" menu's Image gets an image; without one the menu has no Image. */
  images?: ImageSource
  /** Extra plugins, after the field's own. */
  plugins?: Plugin[]
}

/** A field's tie to a shared document: its sync, carets and undo, in place of the field's own history. */
export interface CollabBinding {
  plugins: Plugin[]
}

export interface Field {
  readonly view: EditorView
  readonly schema: Schema
  /** The current value: text, or Markdown with the markdown feature. */
  value(): string
  /** Replaces the content and starts a new undo history, without calling onChange; on a shared document, an edit. */
  setValue(value: string): void
  setReadOnly(readOnly: boolean): void
  /**
   * The field's menu for a right-click or long press at a point: the caret moves there first unless the point is in
   * the selection. The view draws it with the kit's menu, so the browser's own never opens.
   */
  menu(at?: { x: number; y: number }): FieldMenuItem[]
  focus(): void
  destroy(): void
}

/** How a field's value maps to its document. */
interface Codec {
  parse(text: string): Node
  serialize(doc: Node): string
  /** Pasted plain text, when nothing richer came with it. */
  paste(text: string): Slice
  /** Copied content as plain text. */
  copy(slice: Slice): string
}

/** A pasted document as a slice: a paragraph at either end is left open, so it joins the one at the caret. */
export function pasteSlice(doc: Node): Slice {
  const para = doc.type.schema.nodes.paragraph
  return new Slice(doc.content, doc.firstChild?.type === para ? 1 : 0, doc.lastChild?.type === para ? 1 : 0)
}

function codecFor(schema: Schema, f: Features): Codec {
  if (f.formatting && f.markdown) {
    return {
      parse: (t) => parseMarkdown(schema, t),
      serialize: toMarkdown,
      paste: (t) => pasteSlice(parseMarkdown(schema, t)),
      copy: (s) => {
        try {
          return toMarkdown(schema.topNodeType.createChecked(null, s.content))
        } catch {
          return textOf(s.content)
        }
      },
    }
  }
  return {
    parse: (t) => docFromText(schema, t),
    serialize: textOf,
    paste: (t) => pasteSlice(docFromText(schema, t)),
    copy: (s) => textOf(s.content),
  }
}

/** The plugins for a schema and features, in the order they take keys: features first, the base keymap last. */
export function pluginsFor(
  schema: Schema,
  f: Features,
  opts: Pick<FieldOptions, "placeholder" | "mentions" | "images" | "collab"> = {},
): Plugin[] {
  const out: Plugin[] = []
  // Pickers first: while one is open, it takes the arrows, Enter and Escape.
  if (f.mentions && opts.mentions && schema.nodes.mention) out.push(mentions(schema, opts.mentions))
  if (f.formatting && f.slash) out.push(slashMenu(schema, opts.images))
  if (f.formatting && f.shortcuts) out.push(...shortcuts(schema))
  // A shared document's undo is Yjs's, which leaves the others' changes alone.
  if (opts.collab) out.push(...opts.collab.plugins)
  else out.push(history(), keymap({ "Mod-z": undo, "Shift-Mod-z": redo, "Mod-y": redo }))
  // To-dos and tables take Enter and Tab before the lists do.
  if (schema.nodes.task_item) out.push(...blockPlugins(schema))
  if (schema.nodes.image && opts.images?.upload) out.push(imageUploads(opts.images))
  if (f.formatting && f.drag) out.push(keymap(moveKeys), blockDrag())
  if (f.formatting) out.push(formattingKeys(schema))
  out.push(keymap(baseKeymap))
  // A caret beside a table, rule or image where no text can go, so there is a way past one at either end of the field.
  if (f.formatting) out.push(gapCursor())
  if (opts.placeholder) out.push(placeholder(opts.placeholder))
  return out
}

/**
 * Takes in a selection the browser has made that the view has not read yet: it reads the DOM's selection when the
 * browser reports the change, which can come after a key and a click that follow at once.
 */
function readSelection(view: EditorView): void {
  ;(view as unknown as { domObserver?: { flush(): void } }).domObserver?.flush()
}

/** Makes a field in `mount`. */
export function createField(mount: HTMLElement, opts: FieldOptions = {}): Field {
  installStyle(mount.ownerDocument)
  const features = opts.features ?? {}
  const schema = buildSchema({ formatting: features.formatting, mentions: features.mentions, blocks: features.blocks })
  const codec = codecFor(schema, features)
  const plugins = [...pluginsFor(schema, features, opts), ...(opts.plugins ?? [])]
  let readOnly = !!opts.readOnly
  const stateFor = (value: string) => EditorState.create({ schema, doc: codec.parse(value), plugins })

  const view = new EditorView(mount, {
    // A shared document's content comes from its fragment, once the sync plugin's view has started.
    state: stateFor(opts.collab ? "" : (opts.value ?? "")),
    editable: () => !readOnly,
    nodeViews: blockViews(schema, opts.images),
    attributes: () => ({
      class: "rk-editor",
      role: "textbox",
      "aria-multiline": "true",
      ...(opts.label ? { "aria-label": opts.label } : {}),
      ...(opts.labelledBy ? { "aria-labelledby": opts.labelledBy } : {}),
      ...(readOnly ? { "aria-readonly": "true" } : {}),
      spellcheck: opts.spellcheck === false ? "false" : "true",
      ...(features.formatting ? { "data-formatting": "" } : {}),
    }),
    handleDOMEvents: {
      // A right-click inside the selection keeps it, so the menu acts on what was selected.
      mousedown(view, e) {
        if (e.button !== 2) return false
        readSelection(view)
        if (view.state.selection.empty) return false
        const hit = view.posAtCoords({ left: e.clientX, top: e.clientY })
        const { from, to } = view.state.selection
        if (!hit || hit.pos < from || hit.pos > to) return false
        e.preventDefault()
        return true
      },
    },
    clipboardTextParser: (text) => codec.paste(text),
    clipboardTextSerializer: (slice) => codec.copy(slice),
    // Through `this`: a shared document's sync dispatches while the view is still being made.
    dispatchTransaction(this: EditorView, tr: Transaction) {
      const before = this.state.doc
      this.updateState(this.state.apply(tr))
      if (tr.docChanged && !before.eq(this.state.doc)) opts.onChange?.(codec.serialize(this.state.doc))
    },
  })

  // A key the field acted on is the field's: the page around it (a shell's Mod-B, Mod-K or Escape) must not act too.
  const ownKeys = (e: KeyboardEvent) => {
    if (e.defaultPrevented && (e.ctrlKey || e.metaKey || e.altKey || e.key === "Escape")) e.stopPropagation()
  }
  view.dom.addEventListener("keydown", ownKeys)

  return {
    view,
    schema,
    value: () => codec.serialize(view.state.doc),
    setValue(value) {
      // On a shared document this is an edit like any other, which the others see.
      if (opts.collab) view.dispatch(view.state.tr.replaceWith(0, view.state.doc.content.size, codec.parse(value).content))
      else view.updateState(stateFor(value))
    },
    setReadOnly(r) {
      readOnly = r
      // Re-reads editable and attributes.
      view.setProps({})
    },
    menu(at) {
      readSelection(view)
      if (at) selectAt(view, at)
      return fieldMenu(view, { text: () => codec.copy(view.state.selection.content()) }, { formatting: !!features.formatting })
    },
    focus: () => view.focus(),
    destroy: () => {
      view.dom.removeEventListener("keydown", ownKeys)
      view.destroy()
    },
  }
}
