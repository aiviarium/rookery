// Keys (spec/ui.md 5.14): the shell listens on the window in the bubble phase, and an editor that handles a key
// claims it, as Monaco does: it prevents the default and stops the event. A key the shell owns must therefore be
// one Monaco doesn't handle, so these bindings are removed from Monaco's table:
//   - Ctrl/Cmd+Shift+P and F1, Monaco's command palette: Sparrow's palette opens instead
//   - Ctrl/Cmd+K, which starts Monaco's chords (Ctrl+K Ctrl+C and the rest) and is Sparrow's palette key
// Everything else Monaco handles is the editor's: Ctrl+S, Ctrl+Shift+K (delete line), Ctrl+[ and ], and so on.

interface Mods {
  CtrlCmd: number
  Shift: number
}
interface Codes {
  KeyP: number
  KeyK: number
  F1: number
}

/** Keybindings, in Monaco's numbers, that the editor gives up to the shell. */
export function reservedKeys(mod: Mods, code: Codes): number[] {
  return [mod.CtrlCmd | mod.Shift | code.KeyP, code.F1, mod.CtrlCmd | code.KeyK]
}
