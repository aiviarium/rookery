// Editing together, through Yjs: a field given a Y.XmlFragment shows it and writes to it, so every field on the
// same shared document sees each other's changes, and with an awareness, each other's carets. Undo then takes
// back only this person's own changes. The transport (a provider) is the caller's: the field only needs the
// fragment. Yjs comes from this module (EditorModule.yjs), so the fragment and the field share one copy of it.

import { keymap } from "prosemirror-keymap"
import type { Plugin } from "prosemirror-state"
import { redo, undo, yCursorPlugin, ySyncPlugin, yUndoPlugin } from "y-prosemirror"
import * as awarenessProtocol from "y-protocols/awareness"
import * as Y from "yjs"

/** What a field needs to edit a shared document. */
export interface Collab {
  /** The shared content, as the documents keep it (their fragment is named "prosemirror"). */
  fragment: Y.XmlFragment
  /** Who else is here, for their carets; this person's state is set from `user`. */
  awareness?: awarenessProtocol.Awareness
  /** How this person's caret shows to the others. */
  user?: { name: string; color?: string }
}

const COLORS = ["var(--sp-accent)", "var(--sp-info)", "var(--sp-warn)", "var(--sp-danger)", "var(--sp-ok)"]

/** A colour for a name, the same each time: one of the tones, so it follows the theme. */
export function colorFor(name: string): string {
  let h = 0
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return COLORS[h % COLORS.length]!
}

/** Another person's caret: a thin bar with their name above it. */
function caret(user: { name?: string; color?: string }): HTMLElement {
  const color = user.color ?? colorFor(user.name ?? "")
  const el = document.createElement("span")
  el.className = "rk-collab-caret"
  el.style.borderColor = color
  const label = document.createElement("span")
  label.className = "rk-collab-caret__name"
  label.style.background = color
  label.textContent = user.name ?? "Someone"
  el.append(label)
  return el
}

/** Another person's selection, in their colour, faint; colours are tokens, so y-prosemirror's own hex tint won't do. */
function selection(user: { color?: string; name?: string }) {
  const color = user.color ?? colorFor(user.name ?? "")
  return { style: `background-color: color-mix(in srgb, ${color} 25%, transparent)`, class: "ProseMirror-yjs-selection" }
}

/** The plugins for editing `c`, in place of the field's own history: sync, carets, and undo of one's own edits. */
export function collabPlugins(c: Collab): Plugin[] {
  if (c.awareness && c.user) {
    c.awareness.setLocalStateField("user", { name: c.user.name, color: c.user.color ?? colorFor(c.user.name) })
  }
  return [
    ySyncPlugin(c.fragment),
    ...(c.awareness ? [yCursorPlugin(c.awareness, { cursorBuilder: caret, selectionBuilder: selection })] : []),
    yUndoPlugin(),
    keymap({ "Mod-z": undo, "Shift-Mod-z": redo, "Mod-y": redo }),
  ]
}

/** Yjs and its awareness, as the editor module carries them, for a caller to make documents and providers with. */
export const yjs = { Y, awarenessProtocol }
