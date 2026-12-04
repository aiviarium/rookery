# vt

A copy of [`github.com/charmbracelet/x/vt`](https://github.com/charmbracelet/x/tree/main/vt) v0.1.1 (MIT, see
`LICENSE`), the headless terminal emulator rookeryd's terminals run on. It keeps grapheme clusters, wide characters,
styles, links and scrollback, and it is maintained, so it is the emulator Rookery builds on. It is copied rather than
imported because a terminal that a viewer joins later has to be drawn again exactly, and upstream keeps the state that
takes private.

Rookery's changes, each small enough to send upstream:

| File | Change |
| --- | --- |
| `state.go` | Exports the primary screen behind the alternate one, the saved cursor, the pending wrap, the modes, the title, the reported folder and the character sets |
| `state.go` | Takes every byte of an OSC, DCS, SOS, PM or APC string as data, so a UTF-8 character with a byte from 0x80 to 0x9F (✳ in a title) no longer ends it |
| `utf8.go` | Wraps a wide character that does not fit before the right margin instead of dropping it |
| `fastpath_test.go` | Runs 10 of upstream's 300 random seeds, since the unit tests run under the race detector |

`rookery/term`'s corpus tests hold the emulator to xterm.js on recorded programs. To take a newer upstream, copy its
files over these, apply the changes again and run `go test ./rookery/term/...`.
