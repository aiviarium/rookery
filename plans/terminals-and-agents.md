# Terminals, code editing and agents

The console is the main shell, and the next things it has to do well are terminals (TUIs and coding agents), code editing with language servers, and agent systems.

## Where it stands

- **Terminals:** rookeryd runs them itself (section 1). Each account's terminals live in a terminal holder that outlives rookeryd's restarts and updates. A headless emulator keeps every terminal's screen, so a viewer that attaches gets it drawn as it is, then the output that follows.
- **The console** draws terminals with xterm.js (`crow/packages/kit/src/terminal*.ts`), over `Sessions.attach`: output on one byte stream, typing on another, and control frames for resizes, focus and the emulator's replies.
- **Code editor:** Monaco in Crow's Rookery integration, with language servers on the host (`Lsp.connect`).
- **Agents:** a program in a terminal that reports its status (OSC 7501 in its output, or the terminal's status socket) has `agent`. Rookery never reads a screen to infer a state.

## Decisions

1. **rookeryd runs terminals itself.** An outside terminal core was tried first and dropped: it helped less than hoped. Rookery owns the PTYs, the emulator and the attach stream, all in Go, in the one `rookery` program.
2. **The emulator is `charmbracelet/x/vt`,** copied into `rookery/term/vt` with three small changes (its README lists them):
   - it is maintained, and it keeps grapheme clusters, wide characters, styles, links and scrollback
   - `hinshun/vt10x` was too old and too small, and `go-headless-term` keeps one rune a cell, so it drops combining marks
   - the copy exports the state a terminal needs to be drawn again (the primary screen behind the alternate one, the saved cursor, the pending wrap, the modes)
   - it fixes two bugs on the recorded corpus: UTF-8 in a title ended the title, and a wide character at the right margin was dropped
3. **A holder per account keeps the terminals.** rookeryd starts `rookery terminals-holder` as the account:
   - on a host as a transient systemd unit, `rookery-terminals-ACCOUNT`, outside rookeryd's unit, so neither a restart nor an update of rookeryd ends a terminal
   - it serves rookeryd on a Unix socket in `/run/rookeryd/terminals/ACCOUNT/`, which only root and the account reach
   - it holds the PTYs, the programs, the emulators and 2 MiB of raw output per terminal; rookeryd keeps nothing of its own, so after a restart it finds every terminal again
   - one per account keeps the programs' privileges the account's, and a fault in one account's terminals apart from the others
   - the protocol is a JSON line per request, with frames for attaches; its version is in the hello
   - a holder keeps the build it started from until it holds no terminals, then rookeryd has it quit and starts its own
4. **The attach stream is the one the console speaks.** A viewer that joins gets the screen drawn: scrollback, the primary screen behind the alternate one, the cursor, the scroll region, the modes, the kitty keyboard flags, the character sets and the title. A viewer more than 1 MiB behind gets the terminal reset and drawn again instead of what it missed, so a slow viewer costs a bounded queue and never holds up the program.
5. **Who answers a program's queries:** a viewer that types answers them with its own emulator; with none attached, the holder's emulator does, so a program that asks where the cursor is never hangs.

## Tests

- **Terminal core** (`rookery/term`):
  - recorded casts of a shell with combining marks, wide characters and emoji, vim, less, top, nano and Claude Code, held to the screens xterm.js shows (`testdata/xterm-screens.mjs` writes them)
  - every marked screen drawn again by `Serialize` onto a fresh emulator, which then shows the same, also after the program leaves the alternate screen
  - the state plain text loses: colors, links, the scroll region, the saved cursor, origin mode, a pending wrap, line drawing, the kitty flags
- **Holder** (`rookery/term/holder`): attach and its first paint, two viewers and an observer, resizes, a slow viewer's repaint, the emulator answering queries, keep, kill and remove, events.
- **rookeryd** (`rookery/hostd`): grants, attach and control frames, the Terminals methods, a restart of rookeryd with terminals running (in the test's process and with a real holder process), a full-screen program drawn after a restart, agents and templates, and a holder of another build replaced.
- **Console:** real-browser tests in Chromium and WebKit for typing, paste, resize, mouse, reconnect mid-output, observers and the phone key row.
