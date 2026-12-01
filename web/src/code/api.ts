// What the console knows of the code module without loading it: its id, its capability key and the types of what
// it offers. Only types cross over, so the console's bundle stays free of Monaco.

/** One entry of the editor's context menu, shaped as the kit's MenuItem. */
export interface CodeMenuItem {
  label: string
  icon?: string
  disabled?: boolean
  run: () => void
}

export interface CodeOptions {
  /** The text. */
  value: string
  /** The file's path on its host, or just its name: the language comes from the extension. */
  path?: string
  /** A language id (typescript, go, rust, json...), when the path doesn't say. */
  language?: string
  /** The accessible name. */
  label: string
  readOnly?: boolean
  /**
   * A way to show code, not to edit it: read-only, no cursor line, no folding, and the overview ruler off. Without
   * `maxHeight` it fills its container.
   */
  view?: boolean
  /** Sizes the editor to its text, in pixels, up to this much; it then scrolls. For code shown in a flow. */
  maxHeight?: number
  /** Called with the whole text after each edit. */
  onChange?: (value: string) => void
  /** Ctrl/Cmd+S. */
  onSave?: (value: string) => void
  /** Line numbers, minimap and the rest of Monaco's own options, over this module's defaults. */
  options?: Record<string, unknown>
}

export interface CodeEditor {
  value(): string
  setValue(value: string): void
  setReadOnly(readOnly: boolean): void
  /** Monaco's own options, changed on the editor shown (wordWrap, fontSize...). */
  setOptions(options: Record<string, unknown>): void
  /** Changes the language of the text on show. */
  setLanguage(id: string): void
  focus(): void
  /** Measures the container again, for a container Monaco's own observer doesn't see change. */
  layout(): void
  /** Entries for a context menu opened now: Cut, Copy and Paste, and what the language server offers. */
  menu(): CodeMenuItem[]
  /** Runs one of Monaco's actions by id, such as `editor.action.formatDocument`. */
  run(action: string): void
  destroy(): void
}

export interface DiffOptions {
  /** The text before. */
  original: string
  /** The text after: the side that is edited, when it is editable. */
  modified: string
  /** The file's path or name: the language comes from its extension. */
  path?: string
  /** A language id, when the path doesn't say. */
  language?: string
  /** The accessible name. */
  label: string
  /** Whether the modified side can be edited. Default false: a diff is shown. */
  editable?: boolean
  /** Side by side (default) or one column with the changes inline. */
  sideBySide?: boolean
  /** Sizes the editor to its text, in pixels, up to this much; it then scrolls. */
  maxHeight?: number
  /** Called with the modified side's text after each edit. */
  onChange?: (value: string) => void
}

export interface DiffEditor {
  /** The modified side's text. */
  value(): string
  /** Shows other texts, keeping the scroll where it can. */
  setSides(original: string, modified: string): void
  setSideBySide(sideBySide: boolean): void
  /** Moves to the next or previous change. */
  goToChange(which: "next" | "previous"): void
  /** The changes now, as the diff counts them. */
  changes(): number
  focus(): void
  layout(): void
  /** Entries for a context menu opened now. */
  menu(): CodeMenuItem[]
  destroy(): void
}

/**
 * A connection to a language server: one JSON-RPC message per `send` and per message received, as a WebSocket
 * carries them. The host-side runner relays the server's stdio into one of these.
 */
export interface LspChannel {
  send(content: string): void
  onMessage(cb: (data: string) => void): void
  onError(cb: (reason: unknown) => void): void
  onClose(cb: (code: number, reason: string) => void): void
  dispose(): void
}

export interface LanguageServerConfig {
  /** Names the server, such as "gopls". */
  name: string
  /** The language ids whose files the server handles: "go", "typescript", "typescriptreact"... */
  languages: string[]
  /** Opens the connection when the server is attached. */
  open: () => Promise<LspChannel>
  /** The workspace's folder on the host, which the server is rooted in. */
  workspace?: string
  /** The server's own `initializationOptions`. */
  options?: unknown
  /**
   * Opens the connection again when it drops, with the documents still open sent again: `maxAttempts` in a row
   * (default 6), waiting `delayMs` (default 1000) that doubles up to 15 s. Absent: a dropped connection stays closed.
   */
  reconnect?: { maxAttempts?: number; delayMs?: number }
  /** Hears when the server is ready, when its connection dropped and it is being opened again, and when it is over. */
  onState?: (state: "ready" | "reconnecting" | "stopped") => void
}

export interface LanguageServer {
  /** Settles when the server is over: by `dispose`, or from the other end with no reconnecting left to do. */
  closed: Promise<void>
  /** Stops the client and closes the connection. */
  dispose(): Promise<void>
}

/** What the code module provides. */
export interface CodeModule {
  /** Starts Monaco's services the first time, then draws an editor in `mount`. */
  createEditor(mount: HTMLElement, options: CodeOptions): Promise<CodeEditor>
  /** A diff of two texts in `mount`: read-only unless `editable`. */
  createDiffEditor(mount: HTMLElement, options: DiffOptions): Promise<DiffEditor>
  /**
   * Attaches a language server to every editor of its languages, open now or later (files are matched by the
   * model's language). Needs an editor made first: the services start with it.
   */
  attachLanguageServer(config: LanguageServerConfig): Promise<LanguageServer>
  /** A channel on a language server behind a WebSocket. */
  webSocketChannel(url: string): Promise<LspChannel>
}

/** The code module's id, next to the console module's (rookery.console.web → rookery.console.code). */
export const codeModuleId = (consoleModuleId: string) => consoleModuleId.replace(/\.web$/, ".code")

/** The capability key the code module provides under, for its facet (with any peer prefix). */
export const codeKey = (facet: string) => `${facet}.code`
