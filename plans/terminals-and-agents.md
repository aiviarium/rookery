# Terminals, code editing and agents

The console is the main shell, and the next things it has to do well are terminals (TUIs, herdr), code editing with language servers, and agent systems. All of this is essential and starts now, beside the console work (Sparrow phase 6) and the editor fixes.

## Where it stands

- **Terminal:**
  - rookeryd runs a shell in a pty and feeds the output into `hinshun/vt10x`, a small emulator last changed in 2022.
  - The console has no emulator. It polls `Sessions.screen` and draws the lines, and sends keys a few at a time.
  - So frames are dropped or late, unsupported sequences show as escape codes, and TUIs don't work.
- **Code editor:** Crow has `crow.code-editor@1`, a textarea with highlighting on top. It can't grow into a real editor.
- **Agents:** none yet. The rewrite plan already says herdr core replaces Parrot.

## Decisions

1. **herdr core runs the terminals on hosts.**
   - [herdr-core](https://github.com/herdrdev/herdr-core) (`hc`, Apache-2.0, Rust) keeps terminals and coding agents alive and draws nothing.
   - Its API is JSON-RPC (OpenRPC, protocol generation 1), with a framed mode for attach streams. The attach stream gives:
     - a first paint, then raw output
     - CREDIT flow control
     - RESIZE, FOCUS and FACTS from viewers
     - AUTOMATIC_INPUT for query replies
     - observers, and repaint for a viewer that falls behind
   - Events carry status, turns, title, size, foreground process, labels and parent/child terminals. Its emulator is ghostty-vt.
   - rookeryd stops being a terminal emulator: its pty and vt10x sessions are replaced by hc terminals.
2. **The terminal part is in Sparrow:** `sparrow.terminal@1`, a core kit part any module can use: Rookery hosts, herdr in Crow, others.
3. **Monaco is in Rookery,** built on `@codingame/monaco-vscode-api` with `monaco-languageclient`: Monaco with VS Code's services, themes and grammars, and real LSP. It's a mid-level part next to the rich-text editor, lazy-loaded. Crow's `crow.code-editor@1` and DiffView move onto it. Theia is not used.
4. **Herdr is the first agent provider.** Crow gets an agent-system layer with a provider interface; a herdr plugin implements it on herdr core.
5. **Order:**
   - The Electron agent moves to terminals, then herdr, when Electron lands.
   - The Sparrow agent stays on phase 6, including list virtualization and sorting.
   - The Rookery agent does the rich-text editor fixes, then the nav model, then Monaco.

## 1. Hosts run herdr core (Rookery)

- **Install:** rookeryd installs and updates `hc` on every host as part of the Rookery release. It's a pinned herdr-core version, a static binary verified by checksum, shipped like the other release programs, never `curl | sh`. It runs as a user service with lingering enabled, as hc expects.
- **Bridge:** rookeryd opens framed connections to the local core and relays them over the hub. JSON-RPC calls become hub calls, and an attach becomes a hub stream that carries hc's frames unchanged: DATA, CREDIT, CLOSE, RESIZE, FOCUS, FACTS and AUTOMATIC_INPUT, with the negotiated features (`automatic_input`, `resize_notifications`).
- **Access:**
  - hc's socket never leaves the host.
  - rookeryd checks Rookery grants for every call: who may list, read, attach (write), observe, run, send or kill on a host.
  - Attaching and observing are separate grants.
- Rookery's `Sessions` become hc terminals. Existing session views move to the bridge, and vt10x and the screen polling are deleted.
- Remote machines stay Rookery hosts, not `hc machine add`: Rookery already reaches every host. hc's machines stay available to people who use hc directly.

## 2. `sparrow.terminal@1` (Sparrow)

- **The emulator in the browser:**
  - ghostty-vt built for wasm (libghostty-vt), which matches the host's emulator, with xterm.js and its WebGL renderer as the fallback.
  - A short spike picks one, measuring vttest, the TUI corpus, throughput and keystroke latency in Chromium and WebKit.
  - The part hides which one it uses.
- **The stream:** the part speaks hc's attach semantics through a small transport interface, so the same part works over Rookery's bridge or any other provider of that stream:
  - first paint, CREDIT after writing
  - RESIZE on fit, FOCUS, FACTS
  - query replies tagged AUTOMATIC_INPUT at the source
  - observer mode
  - win32-input-mode (CSI ?9001) when asked
- **Features:**
  - the alternate screen and mouse
  - bracketed paste
  - truecolor
  - the kitty keyboard protocol and graphics where the emulator supports them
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
- **Files:** opened through hosts (rookeryd file access, or hc `file.read`, `file.write` and `file.edit` where a terminal's machine is the host), with save, conflict detection and dirty state.
- **LSP:** the language server runs on the host next to the files, as an hc terminal or a rookeryd process. Its stdio is relayed over a hub stream to monaco-languageclient. Start with TypeScript, Go and Rust, plus a way for a plugin to declare more.
- A diff editor for Crow's DiffView, and a read-only mode for showing code.
- Crow's `crow.code-editor@1` is replaced by this.

## 4. Agents (Crow)

- **Agent systems:** a provider interface in Crow covering:
  - list agents and their state
  - start one from a template on a host
  - send work and wait for the turn to end
  - read and attach to its terminal
  - see the tree of agents that started agents
  - stop, keep and remove
  - events
  The UI is built on Crow's parts (agent list and board, status, approvals, composer, ToolSteps where a provider gives structure) and on `sparrow.terminal@1`.
- **The herdr plugin:**
  - The first provider, on the Rookery bridge.
  - Uses hc's `terminal.run`, `send`, `wait`, `keys`, `interrupt`, `read`, `attach` and `label`, plus templates, and `events.subscribe` for live status, turns, foreground and parent/child.
  - Gives agents `hc --skill` as hc intends.
  - Shows each agent's terminal live, with take-over and give-back, and a board of all agents across hosts.
- Herdr's own `herdr` app is not embedded; Crow draws the UI.

## 5. Lists and tables (Sparrow, phase 6)

- One list and table system everywhere, built on a single data model:
  - virtualization for long lists and tables
  - sorting on any column, saved per view
  - consistent selection, keyboard movement, sticky headers, column widths, and empty, loading and error states
  - the same behaviour in the table's phone list layout
- It's part of phase 6, and the table work there covers it.

## Tests

- **Terminal:**
  - vttest and a recorded corpus (vim, htop, less, tmux, lazygit, a curses test app) through hc and the part, comparing screens
  - throughput and keystroke-latency numbers in CI
  - real-browser tests in Chromium and WebKit for typing, paste, resize, mouse, reconnect mid-output, observers and the phone key row
- **Bridge:** frame relay with credit and resize, grants for each call, and losing and reattaching after a core restart.
- **Code editor:** open, edit and save with conflicts, LSP completion and diagnostics against a real language server on a test host, and a browser test in Chromium and WebKit.
- **Agents:** a fake provider for the UI; the herdr plugin against a real hc in CI, starting an agent template that runs a scripted program, sending work, waiting and reading back.
