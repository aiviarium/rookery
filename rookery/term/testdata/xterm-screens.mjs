// Writes casts/NAME.screens.json for each casts/NAME.cast: the screen xterm.js shows at each marker and at the end,
// which the emulator's corpus test compares with. xterm.js is the console's emulator, so it is the reference.
//
//   cd rookery/term/testdata && npm i --no-save @xterm/headless@6 @xterm/addon-unicode-graphemes && node xterm-screens.mjs
import fs from 'node:fs'
import path from 'node:path'
import headless from '@xterm/headless'
import graphemes from '@xterm/addon-unicode-graphemes'

const dir = path.join(path.dirname(new URL(import.meta.url).pathname), 'casts')
for (const f of fs.readdirSync(dir).filter((f) => f.endsWith('.cast')).sort()) {
  const lines = fs.readFileSync(path.join(dir, f), 'utf8').split('\n').filter(Boolean)
  const h = JSON.parse(lines[0])
  const t = new headless.Terminal({ cols: h.width, rows: h.height, allowProposedApi: true, scrollback: 1000 })
  t.loadAddon(new graphemes.UnicodeGraphemesAddon())
  t.unicode.activeVersion = '15-graphemes'
  const write = (s) => new Promise((r) => t.write(s, r))
  const screen = () => {
    const b = t.buffer.active
    const rows = []
    for (let y = 0; y < t.rows; y++) rows.push(b.getLine(b.viewportY + y).translateToString(true))
    // xterm.js counts a cursor waiting to wrap as one past the last column.
    return { lines: rows, row: b.cursorY, col: Math.min(b.cursorX, t.cols - 1), alt: b.type === 'alternate' }
  }
  const out = {}
  for (const l of lines.slice(1)) {
    const [, kind, data] = JSON.parse(l)
    if (kind === 'o') await write(data)
    else if (kind === 'r') t.resize(...data.split('x').map(Number))
    else if (kind === 'm') out[data] = screen()
  }
  out.end = screen()
  fs.writeFileSync(path.join(dir, f.replace(/\.cast$/, '.screens.json')), JSON.stringify(out, null, 1) + '\n')
}
