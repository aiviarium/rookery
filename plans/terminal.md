# A real terminal

The console's terminal is not good enough for daily use, and later we want to run TUIs through it and build herdr on it. This plan replaces it. It is planned, not scheduled: it starts after the console work (Sparrow phase 6) and the editor fixes.

## Where it stands

- rookeryd runs the shell in a pty (`creack/pty`) and feeds the output into `hinshun/vt10x`, a small emulator last changed in 2022 (`rookery/hostd/sessions.go`).
- The console has no emulator. It asks for `Sessions.screen` when the output moved and draws the lines it gets, and sends keys with `Sessions.write` a few at a time (`web/src/terminal.ts`, `web/src/views/session.tsx`).
- So:
  - every frame is a round trip, and fast output or redraws are dropped or late
  - vt10x misses modern sequences, which then show as escape codes
  - there is no alternate screen fidelity, mouse, truecolor, kitty keyboard protocol, OSC 8 links or OSC 52 clipboard
  - TUIs (vim, htop, lazygit, herdr) are unusable

## What we build

**Stream, don't poll**
- Sessions stream raw pty output to the client over one hub stream, and keys, paste and resizes go back over the same stream.
- Flow control: the client acknowledges bytes, and rookeryd pauses reading the pty past a window, so a flood (`cat` of a big file) cannot swamp the link or the browser.
- Each session keeps a bounded byte log, so a client that reconnects asks for "from offset N" and gets the gap or, past the log, a snapshot.

**A real emulator in the browser**
- Use a proven emulator, not our own: xterm.js with its WebGL renderer, or libghostty's wasm build if it is ready by then. Choose by a spike measuring correctness on vttest and the TUIs below, throughput, and input latency in Chromium and WebKit.
- Support:
  - the alternate screen
  - mouse modes
  - bracketed paste
  - truecolor and 256 colours
  - the kitty keyboard protocol
  - OSC 8 links (opened through the shell)
  - OSC 52 clipboard (asking first)
  - title and cwd (OSC 0/2/7)
  - Unicode widths and emoji
  - scrollback search
  - a copy mode
- Fonts and colours come from Sparrow tokens: a terminal palette in `--sp-term-*` for both themes, and the user's monospace font and size.

**The host keeps state for reattach, not for drawing**
- Replace vt10x with a maintained headless emulator, used only to make a snapshot for a client that attaches late or reconnects past the byte log. Candidates: a Go port of libghostty, or running the same emulator as the client headless.
- A snapshot is bytes the client's emulator replays, so both sides agree.

**In the console**
- A Sparrow or Rookery part `terminal@1`:
  - fits its pane, and resizes the pty on layout changes, debounced
  - keeps focus and takes every key while focused; the shell's keys stay out of its way, per spec 5.14
  - offers a kit context menu: copy, paste, select all, search, clear, and open a link
- **Phones:** an extra key row (Esc, Tab, Ctrl, Alt, arrows, |, ~, /), pinch to change the font size, and long-press to select.
- Several sessions per host as tabs, and a session can open in a panel beside a view.

**Later, on top: herdr**
- Herdr lives in Crow and builds on this terminal. It needs:
  - sessions that outlive the client
  - several clients on one session, at most one writing
  - a way to spawn and name sessions from a module
  - the byte log for replay

## Tests

- vttest and a recorded corpus of TUI sessions (vim, htop, less, tmux, lazygit, a curses test app), replayed through rookeryd and the client emulator, comparing screens.
- Throughput and latency numbers in CI: bytes per second without dropped frames, and keystroke-to-echo time over a simulated link.
- Real-browser tests in Chromium and WebKit:
  - typing, paste, resize, mouse in a TUI, reconnect mid-output, and phone key row
