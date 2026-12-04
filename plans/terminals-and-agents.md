# Terminals, code editing and agents

The console is the main shell, and the next things it has to do well are terminals (TUIs and coding agents), code editing with language servers, and agent systems.

## Where it stands

- **Terminals:** rookeryd runs them itself (section 1). Each account's terminals live in a terminal holder that outlives rookeryd's restarts and updates. A headless emulator keeps every terminal's screen, so a viewer that attaches gets it drawn as it is, then the output that follows.
- **The console** draws terminals with xterm.js (`crow/packages/kit/src/terminal*.ts`), over `Sessions.attach`: output on one byte stream, typing on another, and control frames for resizes, focus and the emulator's replies.
- **Code editor:** Monaco in Crow's Rookery integration, with language servers on the host (`Lsp.connect`).
- **Agents:** a coding agent in a terminal is known by its program's name. Its state comes from its profile's states on the labelled tree of its screen (section 6 of the decisions), or else from its output: working while it writes, idle once quiet.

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
6. **Terminal accessibility trees** (`rookery/term/tui`):
   - segmentation reads a screen as a labelled tree with no knowledge of the program: boxes, rules, fills, vertical splits, menus with their selection, lists, tables, inputs, hints, progress and status lines
   - node ids stay the same from screen to screen, by the most similar node of the screen before
   - YAML profiles, one per program, embedded for Claude Code and Codex, tag nodes, name states and define actions; a plugin's feature installs more in `/etc/rookery/tui.d` (`terminalProfiles`)
   - profiles are YAML, which Rookery reads already
   - rookeryd follows a terminal's tree once asked, or once a program a profile knows starts working, reading the screen when output settles (50 ms quiet, at most 300 ms, never in the middle of a synchronized update)
   - `Terminals.tree`, `locate`, `waitFor`, `act`, `select` and `profiles` expose it, and a profile's `agent` map gives `Session.agent` its state, blocked included

## 1. Hosts run terminals (Rookery)

- **Packages:** `rookery/term` (the emulator, `Serialize`, the output ring, key encoding, casts), `rookery/term/vt` (the emulator's copy), `rookery/term/holder` (the holder and its client), and `rookery/hostd/terminals*.go` (rookeryd's side).
- **Access:** rookeryd checks Rookery's grants on every call, as before:
  - sessions of the agent account are everyone's with use on the host
  - root's and the operator's are their opener's and of those who adopted them
  - attaching and only watching (`readOnly`) are separate: a watcher neither types nor resizes
- **Sessions** are terminals (the holders') and processes (rookeryd's own, which end with it). `Terminals` adds what agents need: `run` (with templates from `/etc/rookery/templates.d`), `send` (paste and Enter, once a person typing there has paused, and wait for the turn), `keys` (encoded for the program's keyboard modes, the kitty protocol included), `wait`, `interrupt`, `put`, `label`, `keep` and `kill`.
- **Agent state:** a terminal whose foreground program is a known coding agent (claude, codex and others) has `agent`: its profile's state when the profile maps it (working, idle, or blocked on a permission, a question or a sign-in), else working while it writes and idle once quiet for 2 seconds. A turn ends each time it goes quiet. `send` refuses to type into a blocked agent unless forced.

## 2. The terminal in the console (Crow)

- **The emulator in the browser:** xterm.js with its WebGL renderer, in Crow's kit.
- **The stream:**
  - the screen drawn first, then output
  - resize, focus and replies to the program's queries as control frames
  - an observer mode
- **Features:**
  - the alternate screen and mouse
  - bracketed paste
  - truecolor
  - the kitty keyboard protocol
  - OSC 8 links (opened through the shell)
  - OSC 52 clipboard (asking first)
  - title and cwd
  - Unicode widths
  - scrollback search and a copy mode
- **In the shell:**
  - it takes every key while focused (spec 5.14)
  - a kit context menu: copy, paste, select all, search, clear, open a link
  - it fits its pane and resizes when that changes
  - its colours come from a `--sp-term-*` palette in both themes, and its font from the user's monospace settings
- **Phones:** a key row (Esc, Tab, Ctrl, Alt, arrows, | ~ /), pinch to zoom, and long-press to select.
- **Layout:** several terminals as tabs (`sparrow.tabs@1`), and a terminal in a panel beside a view.

## 3. Code editing (Rookery)

- `rookery.code-editor`, lazy-loaded: Monaco through monaco-vscode-api, with a Sparrow-token theme in both themes, the kit context menu, and phone handling (a read-first view, editing with the on-screen keyboard).
- **Files:** opened through hosts (rookeryd file access), with save, conflict detection and dirty state.
- **LSP:** the language server runs on the host next to the files as a rookeryd process. Its stdio is relayed over a hub stream to monaco-languageclient. Start with TypeScript, Go and Rust, plus a way for a plugin to declare more.
- A diff editor for Crow's DiffView, and a read-only mode for showing code.

## 4. Agents (Crow)

- **Agent systems:** a provider interface in Crow covering:
  - list agents and their state
  - start one from a template on a host
  - send work and wait for the turn to end
  - read and attach to its terminal
  - stop, keep and remove
  - events
  The UI is built on Crow's parts (agent list and board, status, approvals, composer, ToolSteps where a provider gives structure) and on the kit's terminal.
- **Rookery's terminals are the first provider:** `Terminals.run`, `send`, `wait`, `keys`, `interrupt`, `put`, `label` and `kill`, and `Sessions.watch` for live state, with each agent's terminal live, take-over and give-back, and a board of all agents across hosts.

## 5. Lists and tables (Sparrow, phase 6)

- One list and table system everywhere, built on a single data model:
  - virtualization for long lists and tables
  - sorting on any column, saved per view
  - consistent selection, keyboard movement, sticky headers, column widths, and empty, loading and error states
  - the same behaviour in the table's phone list layout
- It's part of phase 6, and the table work there covers it.

## Tests

- **Terminal core** (`rookery/term`):
  - recorded casts of a shell with combining marks, wide characters and emoji, vim, less, top, nano and Claude Code, held to the screens xterm.js shows (`testdata/xterm-screens.mjs` writes them)
  - every marked screen drawn again by `Serialize` onto a fresh emulator, which then shows the same, also after the program leaves the alternate screen
  - the state plain text loses: colors, links, the scroll region, the saved cursor, origin mode, a pending wrap, line drawing, the kitty flags
- **Holder** (`rookery/term/holder`): attach and its first paint, two viewers and an observer, resizes, a slow viewer's repaint, the emulator answering queries, keep, kill and remove, events.
- **Trees** (`rookery/term/tui`): segmentation on screens built in the test, profiles read, labelled and evaluated, actions against a small program in the test, and the built-in profiles scored against 14 recordings of Claude Code and Codex labelled with the state a person sees (three held out while the profiles were written): no wrong state longer than 0.1 s that is not detection lag, every transition seen within 0.5 s, every marker right, and 95% agreement or more.
- **rookeryd** (`rookery/hostd`): grants, attach and control frames, the Terminals methods, a restart of rookeryd with terminals running (in the test's process and with a real holder process), a full-screen program drawn after a restart, agents and templates, and a holder of another build replaced.
- **Console:** real-browser tests in Chromium and WebKit for typing, paste, resize, mouse, reconnect mid-output, observers and the phone key row.
