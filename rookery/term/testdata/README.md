# Recorded terminals

`casts/` holds asciinema v2 recordings of real programs, copied from Parrot's `parrot-term` fixtures, where they were
recorded on 2026-11-14 in throwaway folders with `TERM=xterm-256color`. Each has marker events (`"m"`) at the moments
worth checking.

| Cast | What it shows |
| --- | --- |
| `shell-unicode.cast` | bash: accented text, combining marks, CJK and fullwidth, emoji with modifiers, a ZWJ family and a flag, a wide character at the right margin, SGR styles |
| `vim.cast` | vim 9.1: insert mode with wide characters, numbers, a split, the command line |
| `less.cast` | less 668: paging, a search, the help screen |
| `top.cast` | top from procps-ng 4.0.7 |
| `nano.cast` | nano 8.7.1: text and the save prompt |
| `claude-prompt.cast` | Claude Code 2.1.325: a prompt, its answer and an interruption, with titles in UTF-8 |
| `claude-resize.cast` | Claude Code resized while it answers |

`casts/NAME.screens.json` is what xterm.js, the console's emulator, shows at each marker and at the end. The corpus
tests hold rookeryd's emulator to it. After adding a cast, write them again:

```bash
cd rookery/term/testdata
npm i --no-save @xterm/headless@6 @xterm/addon-unicode-graphemes
node xterm-screens.mjs
```
