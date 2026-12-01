// Formatting by keyboard: marks, block types and lists. Tab indents only inside a list, so elsewhere it still
// moves focus on, as it does from any other field.

import { chainCommands, exitCode, setBlockType, toggleMark, wrapIn } from "prosemirror-commands"
import { keymap } from "prosemirror-keymap"
import type { Schema } from "prosemirror-model"
import { liftListItem, sinkListItem, splitListItem, wrapInList } from "prosemirror-schema-list"
import type { Command, Plugin } from "prosemirror-state"

/** Turns the textblocks in the selection into a heading of this level, or back into paragraphs when they are one. */
export function toggleHeading(schema: Schema, level: number): Command {
  const h = schema.nodes.heading!
  const p = schema.nodes.paragraph!
  return (state, dispatch) => {
    const { $from } = state.selection
    if ($from.parent.type === h && $from.parent.attrs.level === level) return setBlockType(p)(state, dispatch)
    return setBlockType(h, { level })(state, dispatch)
  }
}

/** The formatting keymap for a schema with formatting. */
export function formattingKeys(schema: Schema): Plugin {
  const n = schema.nodes
  const m = schema.marks
  const br: Command = (state, dispatch) => {
    dispatch?.(state.tr.replaceSelectionWith(n.hard_break!.create()).scrollIntoView())
    return true
  }
  // Backspace in an empty heading or code block makes it a paragraph first, as a list item lifts out of its list,
  // so a block that won't join the one before it (a code block's text is code, a table has no end to join) still goes.
  const plainEmpty: Command = (state, dispatch) => {
    const { $cursor } = state.selection as { $cursor?: import("prosemirror-model").ResolvedPos }
    if (!$cursor || $cursor.parent.content.size > 0) return false
    const parent = $cursor.parent
    if (parent.type === n.paragraph || !parent.isTextblock) return false
    return setBlockType(n.paragraph!)(state, dispatch)
  }
  return keymap({
    Backspace: plainEmpty,
    "Mod-b": toggleMark(m.strong!),
    "Mod-i": toggleMark(m.em!),
    "Mod-e": toggleMark(m.code!),
    "Mod-Shift-x": toggleMark(m.strike!),
    "Mod-Alt-0": setBlockType(n.paragraph!),
    "Mod-Alt-1": toggleHeading(schema, 1),
    "Mod-Alt-2": toggleHeading(schema, 2),
    "Mod-Alt-3": toggleHeading(schema, 3),
    "Mod-Shift-7": wrapInList(n.ordered_list!),
    "Mod-Shift-8": wrapInList(n.bullet_list!),
    "Mod-Shift-.": wrapIn(n.blockquote!),
    Enter: splitListItem(n.list_item!),
    Tab: sinkListItem(n.list_item!),
    "Shift-Tab": liftListItem(n.list_item!),
    "Mod-Enter": exitCode,
    "Shift-Enter": chainCommands(exitCode, br),
  })
}
