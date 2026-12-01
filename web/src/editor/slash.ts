// The "/" menu: "/" at the start of a word lists the blocks the field can make, the words after it narrow the list,
// and picking one turns the caret's block into it (or puts a table, rule or image after it).

import { closeHistory } from "prosemirror-history"
import type { Schema } from "prosemirror-model"
import type { Plugin } from "prosemirror-state"
import { type BlockCommand, blockCommands, type ImageSource, matchCommands } from "./blocks"
import { type SuggestItem, suggest } from "./suggest"

type Item = SuggestItem & { cmd: BlockCommand }

export function slashMenu(schema: Schema, images?: ImageSource): Plugin {
  const cmds = blockCommands(schema, images)
  return suggest<Item>({
    char: "/",
    name: "Blocks",
    spaces: true,
    maxQuery: 20,
    hideEmpty: true,
    items: (q) => matchCommands(cmds, q).map((c) => ({ key: c.key, label: c.label, glyph: c.glyph, cmd: c })),
    pick(view, item, range) {
      view.dispatch(view.state.tr.delete(range.from, range.to))
      const done = item.cmd.run(view)
      if (done) void done.then(() => view.dispatch(closeHistory(view.state.tr)))
    },
  })
}
