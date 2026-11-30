// Markdown shortcuts as you type: "# " makes a heading, "- " a list, **text** bold. Backspace straight after one
// takes it back, leaving what was typed.

import { InputRule, inputRules, textblockTypeInputRule, undoInputRule, wrappingInputRule } from "prosemirror-inputrules"
import { keymap } from "prosemirror-keymap"
import type { MarkType, Schema } from "prosemirror-model"
import { type Plugin, TextSelection } from "prosemirror-state"
import { findWrapping } from "prosemirror-transform"

/**
 * Marks the text between a pair of delimiters once the closing one is typed: the delimiters go and the mark stays
 * off for what is typed next. The text has to start and end with a non-space, as in Markdown.
 */
export function markRule(pattern: RegExp, type: MarkType): InputRule {
  return new InputRule(pattern, (state, match, start, end) => {
    // match[1] is the delimited text, match[2] the text inside; the closing delimiter's last character is the one
    // being typed, so it is not in the document yet.
    const [whole, delimited, text] = match
    if (whole === undefined || !delimited || !text) return null
    const d = (delimited.length - text.length) / 2
    const open = start + whole.indexOf(delimited)
    const from = open + d
    const to = from + text.length
    const $open = state.doc.resolve(open)
    const code = state.schema.marks.code
    if ($open.parent.type.spec.code || (code && type !== code && state.doc.rangeHasMark(from, to, code))) return null
    const tr = state.tr.delete(to, end).delete(open, from)
    tr.addMark(open, open + text.length, type.create())
    tr.removeStoredMark(type)
    return tr
  })
}

/** "---" alone in a top-level paragraph becomes a rule, with a paragraph after it to go on typing in. */
function ruleRule(schema: Schema): InputRule {
  const n = schema.nodes
  return new InputRule(/^---$/, (state, _match, start) => {
    const $s = state.doc.resolve(start)
    if ($s.depth !== 1 || $s.parent.type !== n.paragraph) return null
    const before = $s.before()
    const tr = state.tr.replaceWith(before, $s.after(), [n.horizontal_rule!.create(), n.paragraph!.create()])
    return tr.setSelection(TextSelection.create(tr.doc, before + 2))
  })
}

/** "[] " or "[ ] " starts a to-do list, "[x] " one already done. */
function taskRule(schema: Schema): InputRule {
  const n = schema.nodes
  return new InputRule(/^\s*\[([ xX]?)\]\s$/, (state, match, start, end) => {
    const tr = state.tr.delete(start, end)
    const $s = tr.doc.resolve(start)
    const range = $s.blockRange()
    const wrapping = range && findWrapping(range, n.task_list!, null)
    if (!range || !wrapping) return null
    const checked = /x/i.test(match[1] ?? "")
    tr.wrap(
      range,
      wrapping.map((w) => (w.type === n.task_item ? { type: w.type, attrs: { checked } } : w)),
    )
    return tr
  })
}

/** The rules and Backspace-to-undo for a schema with formatting. */
export function shortcuts(schema: Schema): Plugin[] {
  const n = schema.nodes
  const m = schema.marks
  const rules: InputRule[] = [
    textblockTypeInputRule(/^(#{1,3})\s$/, n.heading!, (match) => ({ level: match[1]!.length })),
    wrappingInputRule(/^\s*>\s$/, n.blockquote!),
    wrappingInputRule(/^\s*([-+*])\s$/, n.bullet_list!),
    wrappingInputRule(
      /^\s*(\d+)\.\s$/,
      n.ordered_list!,
      (match) => ({ order: Number(match[1]) }),
      (match, node) => node.childCount + node.attrs.order === Number(match[1]),
    ),
    textblockTypeInputRule(/^```([\w+#-]*)\s$/, n.code_block!, (match) => ({ language: match[1] ?? "" })),
    ruleRule(schema),
    ...(n.task_list ? [taskRule(schema)] : []),
    // Bold before italic: "**a**" must not end as italic "*a*" inside stars.
    markRule(/(?:^|[^*\w])(\*\*([^*\s](?:[^*]*[^*\s])?)\*\*)$/, m.strong!),
    markRule(/(?:^|[^_\w])(__([^_\s](?:[^_]*[^_\s])?)__)$/, m.strong!),
    markRule(/(?:^|[^*\w])(\*([^*\s](?:[^*]*[^*\s])?)\*)$/, m.em!),
    markRule(/(?:^|[^_\w])(_([^_\s](?:[^_]*[^_\s])?)_)$/, m.em!),
    markRule(/(?:^|[^~])(~~([^~\s](?:[^~]*[^~\s])?)~~)$/, m.strike!),
    markRule(/(?:^|[^`])(`([^`]+)`)$/, m.code!),
  ]
  return [inputRules({ rules }), keymap({ Backspace: undoInputRule })]
}
