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
