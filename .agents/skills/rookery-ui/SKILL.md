---
name: rookery-ui
description: "Use when building or changing Rookery's console (web/): its places, views and flows on Sparrow's UI kit, and the mid-level parts Rookery holds for Crow and other consumers, such as the rich-text editor. Covers uiFor and Ctx, where each part lives, lazy modules, and how the console is tested in happy-dom and in real browsers."
---

# Rookery's UI

Rookery's console is a web module the hub's Sparrow client loads. It draws everything with Sparrow's UI kit and adds the platform's places: hosts, machines, mesh, services, projects, people, plugins and settings. It also holds the mid-level parts that sit between Sparrow's kit and Crow's feature packages (`plans` in Sparrow: `design-system.md`, "Where each part goes").

Three levels:

| Level | Where | What |
| --- | --- | --- |
| Core | Sparrow, `packages/ui/src/kit` (here from `vendor/sparrow`) | The kit: buttons, fields, forms, tables, dialogs, the part registry, the nav model |
| Mid | Rookery, `web/src` | The platform's places, and parts others build on: the rich-text editor, and later people and space pickers, activity and comments, a plugin's settings UI |
| High | Crow | Feature packages: chat and agents, diffs, boards |

No explanatory prose in views: labels, titles and errors only. Express a constraint in the UI (don't offer what isn't allowed), not in a sentence.

Use the kit first. Before you write a widget, look for it in the kit (`@aiviarium/sparrow-client/ui`). A generic widget Rookery is missing belongs in Sparrow's kit, not here. The `sparrow-ui` skill covers the kit itself, once it is in Sparrow; the `ui-sdk` skill covers the behaviours under it.

## How the module starts

- `web/src/index.tsx` is the entry: `register(host)` gets the client's `ModuleHost`.
- `uiFor(host)` gives the module its `Ui` handle: `ui.place`, `ui.view`, `ui.command`, `ui.part`, `ui.override`, `ui.toast`, `ui.confirm`, `ui.prompt`, `ui.nav`. Every id and part name it registers is under the facet's name, `rookery.console.*`. `sparrow.*` parts are the kit's: override them, never define them.
- `registerConsole` in `web/src/app.tsx` registers the places and views. Each screen gets a `Ctx` (`web/src/views/common.tsx`):

| Field | What it is |
| --- | --- |
| `api` | The typed RPC client for Rookery's facets (`web/src/api.ts`); `api.has(facet)` says whether the hub offers it |
| `ui` | The `Ui` handle |
| `ns` | The facet's name, the namespace of every id |
| `caps` | The client's capability bus, when there is one |
| `editor` | Loads the rich-text editor's lazy module; absent where it can't load |

- `common.tsx` has the shared frame: `Page`, `Section`, `Loading`, `Missing`, `useAction`, `usePeople`. `load()` in `web/src/load.ts` loads data into a view.

## Where the parts live

| Part | Files |
| --- | --- |
| A place and its views | `web/src/views/<place>.tsx` |
| The rich-text editor | `web/src/editor/` (lazy module `rookery.console.editor`) |
| The editor in a view | `web/src/views/richtext.tsx` (`RichText`) |
| The code editor | `web/src/code/` (lazy module `rookery.console.code`) |
| The code editor in a view | `web/src/views/code.tsx` (`CodeEditor`) |

## The rich-text editor

A text field first: typing, selection, undo, paste, composition and the caret behave as a good text field's do, on desktop and phone. Each feature on top is a ProseMirror plugin a field can leave out.

| File | What it is |
| --- | --- |
| `field.ts` | `createField(mount, options)`: the core, with history and the base keymap |
| `schema.ts` | The schema for the features turned on; a plain field has paragraphs only |
| `plain.ts` | Plain text in and out: a line is a paragraph |
| `formatting.ts` | Formatting keys (`formatting`) |
| `shortcuts.ts` | Markdown shortcuts as you type (`shortcuts`) |
| `markdown.ts` | Markdown in and out, and Markdown paste (`markdown`); a mention is `[Name](user://<hex>)` |
| `suggest.ts` | The picker a trigger character opens: keys, taps, and a bottom sheet on a phone |
| `mentions.ts` | `@` mentions from a `MentionSource` (`mentions`); `views/people.ts` makes one from `Users.search` |
| `blocks.ts`, `markdown-blocks.ts` | Callouts, to-dos, tables and images (`blocks`), and their Markdown as GitHub writes it |
| `slash.ts` | The `/` menu of blocks (`slash`); Image only with an `ImageSource` (`views/images.ts` uploads to `rookery.blobs` (`/blobs/<id>`), or takes an address) |
| `drag.ts` | A handle to drag blocks by mouse or finger, and Mod-Shift-Up/Down to move them (`drag`) |
| `tables.ts` | Tables in `blocks`: Tab through cells (past the last adds a row), column resizing, a line kept below a final table, deleting a whole selected table, and the row and column commands |
| `menu.ts` | The field's menu (`Field.menu(at)`): clipboard, select all, formatting, "Turn into", table commands; `RichText` draws it with the kit's `PointMenu` on a right-click or long press |
| `collab.ts`, `collab-module.ts`, `shared.ts` | Optional shared editing on a Yjs fragment, in the lazy `rookery.console.collab` module, which uses the editor module's ProseMirror; `CollabModule.bind` makes a field's `collab` option, `ctx.collab()` loads it |
| `placeholder.ts`, `style.ts` | The placeholder, and the look in the kit's tokens |
| `module.ts`, `api.ts` | The lazy module's entry, and what the console knows of it without loading it |

In a view, use `RichText`:

```tsx
<RichText ctx={ctx} label="About" value={text()} onChange={setText} features={{ formatting: true, shortcuts: true, markdown: true }} />
```

It draws the kit's text area until the editor's module has loaded, and keeps it where the module can't load.

Rules for the editor:

- A new feature is a plugin of its own in `web/src/editor/`, off unless the field asks for it.
- Never import from `web/src/editor/` in the console except types and `api.ts`: that would pull ProseMirror into the eager bundle. Check the size `bun run build` prints for `console.js`.
- Code is not edited here: use the code editor below.

## The code editor

Monaco through `@codingame/monaco-vscode-api`: VS Code's own services (models, languages, TextMate grammars, themes, configuration) around standalone editors, started by `monaco-languageclient`'s `MonacoVscodeApiWrapper`. Not plain `monaco-editor`, not Theia. It is one lazy module, `rookery.console.code`, about 14 MB (3.5 MB gzipped), so the console's bundle must not import from `web/src/code/` except `api.ts` (types, ids).

| File | What it is |
| --- | --- |
| `api.ts` | `CodeModule.createEditor(mount, options)`, `CodeEditor`, ids; all the console knows of the module |
| `module.ts`, `editor.ts` | The entry, and the services and editors: one shared start, models by file path, `menu()` for the context menu |
| `theme.ts` | Monaco's colours and TextMate rules from `--sp-*` tokens, read as computed on the page (light and dark, the accent, a hub's changes); `--sp-syn-*` colour the syntax. No literal colours |
| `keys.ts` | The keys Monaco gives up to the shell |
| `grammars.ts` | The languages, as VS Code's default extensions |
| `lsp.ts` | Language servers: `attachLanguageServer` runs monaco-languageclient on an `LspChannel` (one JSON-RPC message per frame, as a WebSocket carries it), `webSocketChannel(url)` opens one |
| `workers.ts`, `*.worker.ts` | Monaco's workers, built into the module as text and started from Blobs |
| `views/fileeditor.tsx` | `FileEditor`: a host file in `CodeEditor` with save (`Files.write` with `ifMatch`), conflicts, a watch on the file, and its language server |
| `views/code.tsx` | `CodeEditor` for views: a text area until the module loads (and where it can't), the kit's `ContextMenu` around the editor; `view` makes it read-only and quiet and `maxHeight` sizes it to its text. `CodeDiff`: two texts compared (side by side or inline, read-only), a code block where Monaco can't load |

Rules:

- Keys (spec/ui.md 5.14): the shell listens on the window in the bubble phase. Monaco claims the keys it handles (it prevents the default and stops the event), so a key the shell owns must be one Monaco doesn't handle. `keys.ts` removes Ctrl/Cmd+Shift+P and F1 (Monaco's palette) and Ctrl/Cmd+K (its chord prefix) from Monaco's table. Everything else Monaco binds is the editor's.
- Context menu: Monaco's own is off (`contextmenu: false`); the kit's `ContextMenu` opens on right-click, long-press and the menu key, with items from `editor.menu()` made as it opens.
- The look comes from tokens only: add a Monaco colour to `workbenchColors` from a `--sp-*` token, never a literal.
- A diff is `createDiffEditor` / `CodeDiff`: both models live under made-up `rookery-diff:` addresses (so never meet an open file or its language server), the language is looked up by file name, and `view`/`maxHeight` work as for an editor. For Crow's DiffView and similar.
- Monaco throws on every blur while the window has focus (its `trackFocus(window)`); `tools/code.ts` `codePatches` fixes the line, and the build fails if Monaco moves it.
- The module is one file: `web/tools/code.ts` embeds the workers, the default extensions' files (as `data:` URLs) and the Oniguruma wasm, and turns the packages' CSS into a `<style>`. A build inside a Bun plugin hangs: workers are built before the module (`buildWorker`).
- LSP: a server attaches to every model of its `languages`, open now or later; the models' URIs are `file://` paths on the host. `attachLanguageServer` takes `reconnect` (a dropped connection is opened again and the open documents are sent again) and `onState`. On a host, `Lsp.servers` and `Lsp.connect` (rookeryd, `rookery/hostd/lsp.go`) run the server as the agent account in a workspace and relay its stdio, LSP frames unchanged, as byte streams; the built-in servers are gopls, typescript-language-server and rust-analyzer when they are on the agent's PATH or in its `go/bin`, `.cargo/bin`, `.local/bin`, `.npm-global/bin` or `.bun/bin`. A host declares more with one JSON file each in `/etc/rookery/lsp.d/` (`name`, `languages`, `extensions`, `rootMarkers`, `command`); a plugin's feature writes the file, and only root writes there, so a caller never names a command. `web/src/lsp.ts` is the console's side: `lspChannel` (a call as an `LspChannel`), `serverFor` and `workspaceOf` (the nearest folder with a root marker), and `shareServer` (one server for all the editors of a workspace). `FileEditor` attaches the file's server once Monaco is up and shows its state; it does not for files opened as another account, since the server sees the agent's files.
- Test it in a real browser: `make web-code-e2e` (`web/e2e/code.ts`, Chromium) opens a file, types, checks the highlighting colours against the tokens in both themes, and checks the keys and a language server over a WebSocket (diagnostics, hover, completion).

## Files

`web/src/views/files.tsx` (`filesViews`, wired by `hostViews`) is a host's Files: the browser, a file as a segment of its own, and a panel for a quick look.

- The browser: one Location popover (the roots and, for a manager, "Act as"), a path bar of clickable segments (click the empty part or Ctrl+L to type a path), a View popover (hidden files, the Size, Changed and Mode columns), refresh and upload. The rows are the kit's `Table`, sorted by us (folders first, then the column) and kept per device with the view options. A double-click or Enter opens a row, a tap does on a phone; a row's menu has Open, Preview, Download, Copy path, Rename (a file, by writing the new name without overwrite, then removing the old) and Delete. Dropping files on the browser uploads them.
- A file opens as a `k.file` segment (`${ns}.file.edit`, `fill`): `FileEditor` with the code editor filling the view (the console lifts the 1040px column for it, `:has(.rk-file-view)`), Save, Revert, wrap, copy and download in a toolbar, read-only for logs and files bigger than one read. A picture is shown, other binary files offer Download. A link opens its target.
- The panel (`${ns}.file`) is a read-only preview with a button to open the file whole.
- No prose in any of it: labels, badges and errors only.

## Lazy modules

A heavy part ships as a lazy web module next to the console's. `web/tools/bundle.ts` builds each entry into `rookery/console/bundle/`, and `rookery/console/console.go` publishes it in `web.modules` with `Eager` false. The console loads it with `host.loadLazy(id)`; the module provides its API on the capability bus with `host.provide`.

## Phones

Every part works at 375px wide when it lands: touch targets of at least 44px, no hover-only actions, text at 16px or more in fields on a touch screen so the page doesn't zoom.

## Tests

| What | Where | Run |
| --- | --- | --- |
| Logic and screens in happy-dom | `web/test/*.test.ts(x)`, drawn with `draw()` from `test/render.ts` against `FakeRpc` | `cd web && bun --conditions=browser test` |
| The console end to end, in Chromium against webdev | `web/e2e/console.ts` | `make web-e2e` |
| The editor in Chromium and WebKit, desktop and phone | `web/e2e/editor.ts` | `make web-editor-e2e` |
| The editor in the console in Sparrow's shell, real keys and its menu, on Postgres | `web/e2e/editor-console.ts` | `make web-editor-console-e2e` |
| The code editor in Chromium | `web/e2e/code.ts` | `make web-code-e2e` |

Caret, selection, composition (IME), paste and drag need a real browser: test them in `e2e/editor.ts`, not happy-dom. Then the checks:

```sh
cd web && npx tsc --noEmit -p . && bun --conditions=browser test && npx biome check --write src test && bun run build
```

Commit the rebuilt `rookery/console/bundle`. To look at a change, run webdev on a port of your own (`go run ./rookery/cmd/webdev -listen 127.0.0.1:PORT`); add `-postgres URL` (from `make pg-up`) for projects, settings and people.
