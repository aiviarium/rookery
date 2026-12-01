// Tables in the blocks feature: cells you move through with Tab (past the last one makes a row), columns you
// resize by their edge, a whole table selected and deleted like any other block, and the row and column commands
// the field's menu offers.

import { keymap } from "prosemirror-keymap"
import { type Command, type EditorState, Plugin } from "prosemirror-state"
import {
  addColumnAfter,
  addColumnBefore,
  addRowAfter,
  addRowBefore,
  CellSelection,
  columnResizing,
  deleteColumn,
  deleteRow,
  deleteTable,
  goToNextCell,
  isInTable,
  mergeCells,
  splitCell,
  TableMap,
  tableEditing,
  toggleHeaderRow,
} from "prosemirror-tables"

/** Tab moves to the next cell; from the last one it adds a row and goes into it. */
export const nextCellOrRow: Command = (state, dispatch, view) => {
  if (!isInTable(state)) return false
  if (goToNextCell(1)(state, dispatch)) return true
  if (!dispatch || !view) return true
  addRowAfter(state, dispatch)
  return goToNextCell(1)(view.state, dispatch)
}

/** Whether every cell of the table is selected, so a delete takes the table and not just what is in its cells. */
function wholeTable(state: EditorState): boolean {
  const sel = state.selection
  if (!(sel instanceof CellSelection)) return false
  const table = sel.$anchorCell.node(-1)
  const map = TableMap.get(table)
  return sel.isRowSelection() && sel.isColSelection() && map.width * map.height > 0
}

/** Backspace or Delete with the whole table selected deletes it. */
const deleteWholeTable: Command = (state, dispatch) => (wholeTable(state) ? deleteTable(state, dispatch) : false)

/**
 * A paragraph after a table that ends the document, so there is always a line below it to click into, type in, or
 * Backspace from to delete the table.
 */
const lineAfter = new Plugin({
  appendTransaction(trs, _old, state) {
    if (!trs.some((tr) => tr.docChanged)) return null
    const last = state.doc.lastChild
    if (last?.type.spec.tableRole !== "table") return null
    return state.tr.insert(state.doc.content.size, state.schema.nodes.paragraph!.create())
  },
})

/** The plugins: the keys, then column resizing before table editing, as prosemirror-tables asks. */
export function tablePlugins(): Plugin[] {
  return [
    // The keys come before table editing, which would otherwise only empty the cells of a whole selected table.
    keymap({
      Tab: nextCellOrRow,
      "Shift-Tab": goToNextCell(-1),
      Backspace: deleteWholeTable,
      Delete: deleteWholeTable,
      "Mod-Backspace": deleteWholeTable,
    }),
    columnResizing({ handleWidth: 6, cellMinWidth: 80, lastColumnResizable: false }),
    tableEditing(),
    lineAfter,
  ]
}

/** A command of the table menu. */
export interface TableCommand {
  key: string
  label: string
  run: Command
  danger?: boolean
}

/** What can be done to the table at the selection, for the field's menu. Empty outside a table. */
export function tableCommands(state: EditorState): TableCommand[] {
  if (!isInTable(state)) return []
  const all: TableCommand[] = [
    { key: "row-above", label: "Insert row above", run: addRowBefore },
    { key: "row-below", label: "Insert row below", run: addRowAfter },
    { key: "col-left", label: "Insert column left", run: addColumnBefore },
    { key: "col-right", label: "Insert column right", run: addColumnAfter },
    { key: "merge", label: "Merge cells", run: mergeCells },
    { key: "split", label: "Split cell", run: splitCell },
    { key: "header", label: "Header row", run: toggleHeaderRow },
    { key: "del-row", label: "Delete row", run: deleteRow, danger: true },
    { key: "del-col", label: "Delete column", run: deleteColumn, danger: true },
    { key: "del-table", label: "Delete table", run: deleteTable, danger: true },
  ]
  // Only what applies now: merge needs several cells, split a merged one.
  return all.filter((c) => c.run(state))
}
