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

/** What the code module provides. */
export interface CodeModule {
  /** Starts Monaco's services the first time, then draws an editor in `mount`. */
  createEditor(mount: HTMLElement, options: CodeOptions): Promise<CodeEditor>
}

/** The code module's id, next to the console module's (rookery.console.web → rookery.console.code). */
export const codeModuleId = (consoleModuleId: string) => consoleModuleId.replace(/\.web$/, ".code")

/** The capability key the code module provides under, for its facet (with any peer prefix). */
export const codeKey = (facet: string) => `${facet}.code`
