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

const COLORS = ["#b5d94c", "#6aa8ff", "#e8b54a", "#ef6a6a", "#5fcf80", "#c58af9", "#4fd1c5"]

/** A colour for a name, the same each time. */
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

/** The plugins for editing `c`, in place of the field's own history: sync, carets, and undo of one's own edits. */
export function collabPlugins(c: Collab): Plugin[] {
  if (c.awareness && c.user) {
    c.awareness.setLocalStateField("user", { name: c.user.name, color: c.user.color ?? colorFor(c.user.name) })
  }
  return [
    ySyncPlugin(c.fragment),
    ...(c.awareness ? [yCursorPlugin(c.awareness, { cursorBuilder: caret })] : []),
    yUndoPlugin(),
    keymap({ "Mod-z": undo, "Shift-Mod-z": redo, "Mod-y": redo }),
  ]
}

/** Yjs and its awareness, as the editor module carries them, for a caller to make documents and providers with. */
export const yjs = { Y, awarenessProtocol }
