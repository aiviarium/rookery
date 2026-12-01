// Monaco through monaco-vscode-api: VS Code's own services (models, languages, TextMate grammars, themes,
// configuration) around standalone editors. The first editor starts the services; later ones share them.

import { updateUserConfiguration } from "@codingame/monaco-vscode-configuration-service-override"
import * as monaco from "@codingame/monaco-vscode-editor-api"
import { MonacoVscodeApiWrapper } from "monaco-languageclient/vscodeApiWrapper"
import type { CodeEditor, CodeMenuItem, CodeOptions, DiffEditor, DiffOptions } from "./api"
import { reservedKeys } from "./keys"
import { themeConfiguration } from "./theme"
import { workerFactory } from "./workers"

/** The page's computed value of a CSS expression, as the editor's container sees it. */
function reader(at: HTMLElement) {
  return (expr: string): string => {
    const probe = document.createElement("span")
    probe.style.cssText = "position:absolute;visibility:hidden;pointer-events:none"
    probe.style.color = expr
    at.appendChild(probe)
    const value = getComputedStyle(probe).color
    probe.remove()
    return value
  }
}

const isDark = (at: HTMLElement) => getComputedStyle(at).getPropertyValue("--sp-scheme").trim() !== "light"

/** Settings that are not the theme: they are the same for every editor. */
const baseSettings = {
  "editor.minimap.enabled": false,
  "editor.scrollBeyondLastLine": false,
  "editor.renderWhitespace": "selection",
  "editor.fontLigatures": false,
  "editor.bracketPairColorization.enabled": true,
  "editor.guides.bracketPairs": false,
  "workbench.colorTheme": "Dark Modern",
  "extensions.autoUpdate": false,
  "telemetry.telemetryLevel": "off",
}

let starting: Promise<void> | undefined
const mounts = new Set<HTMLElement>()

function configurationFor(at: HTMLElement): string {
  return JSON.stringify({ ...baseSettings, ...themeConfiguration(reader(at), isDark(at)) })
}

/** Resolves once the services have started; rejects when no editor has been made to start them. */
export function whenStarted(): Promise<void> {
  return starting ?? Promise.reject(new Error("make an editor first: the code module's services start with it"))
}

/** Starts Monaco's services once; every editor waits for the same start. */
function start(at: HTMLElement): Promise<void> {
  starting ??= (async () => {
    const wrapper = new MonacoVscodeApiWrapper({
      $type: "extended",
      viewsConfig: { $type: "EditorService" },
      userConfiguration: { json: configurationFor(at) },
      monacoWorkerFactory: workerFactory,
    })
    await wrapper.start({ caller: "rookery.console.code" })
    await import("./grammars")
    reserveKeys()
    watchTheme()
  })()
  starting.catch(() => {
    starting = undefined
  })
  return starting
}

/** Frees the keys the shell owns: an editor that isn't handling a key lets it reach the window. */
function reserveKeys() {
  monaco.editor.addKeybindingRules(
    reservedKeys(monaco.KeyMod, monaco.KeyCode).map((keybinding) => ({ keybinding, command: null })),
  )
}

/** Themes Monaco again when the page's theme or tokens change (data-theme, the accent, a hub's style). */
function watchTheme() {
  let queued = false
  const apply = () => {
    queued = false
    const at = [...mounts][0]
    if (at) void updateUserConfiguration(configurationFor(at))
  }
  new MutationObserver(() => {
    if (!queued) {
      queued = true
      requestAnimationFrame(apply)
    }
  }).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "style", "class"], subtree: true })
}

let anonymous = 0
const used = new Map<string, number>()

function modelFor(options: CodeOptions): { model: monaco.editor.ITextModel; release: () => void } {
  const uri = options.path
    ? monaco.Uri.file(options.path.startsWith("/") ? options.path : `/${options.path}`)
    : monaco.Uri.parse(`inmemory://rookery/${++anonymous}`)
  const key = uri.toString()
  let model = monaco.editor.getModel(uri)
  if (!model) model = monaco.editor.createModel(options.value, options.language, uri)
  else if (model.getValue() !== options.value) model.setValue(options.value)
  if (options.language && model.getLanguageId() !== options.language) monaco.editor.setModelLanguage(model, options.language)
  used.set(key, (used.get(key) ?? 0) + 1)
  return {
    model,
    release: () => {
      const n = (used.get(key) ?? 1) - 1
      if (n > 0) used.set(key, n)
      else {
        used.delete(key)
        model?.dispose()
      }
    },
  }
}

function fontOf(at: HTMLElement) {
  const style = getComputedStyle(at)
  const size = Number.parseFloat(style.getPropertyValue("--sp-fs-body")) || 13
  return { family: style.getPropertyValue("--sp-mono").trim() || "monospace", size }
}

/** What a view of code (not an editor) turns off. */
const viewOptions = {
  readOnly: true,
  renderLineHighlight: "none",
  folding: false,
  occurrencesHighlight: "off",
  selectionHighlight: false,
  overviewRulerLanes: 0,
  hideCursorInOverviewRuler: true,
  overviewRulerBorder: false,
  scrollBeyondLastLine: false,
  guides: { indentation: false },
} as const

/** Keeps the mount as tall as the text, up to a limit. */
function fitHeight(
  mount: HTMLElement,
  editor: { getContentHeight(): number; onDidContentSizeChange: monaco.editor.IStandaloneCodeEditor["onDidContentSizeChange"] },
  max: number,
) {
  const fit = () => {
    mount.style.height = `${Math.min(Math.max(editor.getContentHeight(), 0), max)}px`
  }
  fit()
  return editor.onDidContentSizeChange(fit)
}

export async function createEditor(mount: HTMLElement, options: CodeOptions): Promise<CodeEditor> {
  await start(mount)
  mounts.add(mount)
  const { model, release } = modelFor(options)
  const font = fontOf(mount)
  const editor = monaco.editor.create(mount, {
    model,
    ariaLabel: options.label,
    automaticLayout: true,
    contextmenu: false,
    fixedOverflowWidgets: true,
    fontFamily: font.family,
    fontSize: font.size,
    lineHeight: Math.round(font.size * 1.55),
    padding: { top: 8, bottom: 8 },
    ...(options.view ? viewOptions : {}),
    ...(options.view ? {} : { readOnly: options.readOnly ?? false }),
    ...(options.options ?? {}),
  })
  const fit = options.maxHeight ? fitHeight(mount, editor, options.maxHeight) : undefined
  const content = model.onDidChangeContent(() => options.onChange?.(model.getValue()))
  if (options.onSave) {
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => options.onSave?.(model.getValue()))
  }

  const act = (id: string) => () => {
    editor.focus()
    void editor.getAction(id)?.run()
  }
  const can = (id: string) => editor.getAction(id)?.isSupported() ?? false
  const selection = () => {
    const s = editor.getSelection()
    return s && !s.isEmpty() ? model.getValueInRange(s) : ""
  }
  const alive = () => !model.isDisposed()

  return {
    value: () => model.getValue(),
    setValue(value) {
      if (alive() && value !== model.getValue()) model.setValue(value)
    },
    setReadOnly: (readOnly) => editor.updateOptions({ readOnly }),
    setOptions: (o) => editor.updateOptions(o),
    setLanguage: (id) => monaco.editor.setModelLanguage(model, id),
    focus: () => editor.focus(),
    layout: () => editor.layout(),
    menu(): CodeMenuItem[] {
      const hasSelection = selection() !== ""
      const writable = !editor.getOption(monaco.editor.EditorOption.readOnly)
      return [
        {
          label: "Cut",
          disabled: !hasSelection || !writable,
          run: () => {
            void navigator.clipboard?.writeText(selection())
            editor.focus()
            editor.trigger("menu", "deleteLeft", null)
          },
        },
        { label: "Copy", disabled: !hasSelection, run: () => void navigator.clipboard?.writeText(selection()) },
        {
          label: "Paste",
          disabled: !writable,
          run: () => {
            editor.focus()
            void navigator.clipboard?.readText().then((text) => editor.trigger("menu", "type", { text }))
          },
        },
        { label: "Select all", run: act("editor.action.selectAll") },
        {
          label: "Go to definition",
          disabled: !can("editor.action.revealDefinition"),
          run: act("editor.action.revealDefinition"),
        },
        {
          label: "Find references",
          disabled: !can("editor.action.referenceSearch.trigger"),
          run: act("editor.action.referenceSearch.trigger"),
        },
        { label: "Rename symbol", disabled: !can("editor.action.rename"), run: act("editor.action.rename") },
        { label: "Format document", disabled: !can("editor.action.formatDocument"), run: act("editor.action.formatDocument") },
        { label: "Find", run: act("actions.find") },
      ]
    },
    run: (action) => void editor.getAction(action)?.run(),
    destroy() {
      content.dispose()
      fit?.dispose()
      editor.dispose()
      release()
      mounts.delete(mount)
    },
  }
}

/** The language a file name says, from the extensions and names the loaded grammars declare. */
function languageOfName(path: string): string | undefined {
  const name = path.slice(path.lastIndexOf("/") + 1)
  const dot = name.lastIndexOf(".")
  const ext = dot > 0 ? name.slice(dot).toLowerCase() : undefined
  const langs = monaco.languages.getLanguages()
  return (
    langs.find((l) => l.filenames?.includes(name))?.id ??
    (ext ? langs.find((l) => l.extensions?.some((e) => e.toLowerCase() === ext))?.id : undefined)
  )
}

/** The models of a diff: two texts under made-up addresses, so they never meet a file open elsewhere. */
function diffModels(o: DiffOptions) {
  const path = o.path ? (o.path.startsWith("/") ? o.path : `/${o.path}`) : "/text"
  const n = ++anonymous
  // The addresses are not files, so the language is not found by the model's address: it is looked up by name.
  const language = o.language ?? languageOfName(path)
  const make = (side: string, text: string) =>
    monaco.editor.createModel(text, language, monaco.Uri.from({ scheme: "rookery-diff", path, query: `${side}-${n}` }))
  return { original: make("original", o.original), modified: make("modified", o.modified) }
}

export async function createDiffEditor(mount: HTMLElement, options: DiffOptions): Promise<DiffEditor> {
  await start(mount)
  mounts.add(mount)
  const font = fontOf(mount)
  const models = diffModels(options)
  const editor = monaco.editor.createDiffEditor(mount, {
    ariaLabel: options.label,
    automaticLayout: true,
    contextmenu: false,
    fixedOverflowWidgets: true,
    fontFamily: font.family,
    fontSize: font.size,
    lineHeight: Math.round(font.size * 1.55),
    renderSideBySide: options.sideBySide ?? true,
    readOnly: !options.editable,
    originalEditable: false,
    ignoreTrimWhitespace: false,
    renderOverviewRuler: false,
    scrollBeyondLastLine: false,
    enableSplitViewResizing: false,
    // A narrow container shows the changes inline rather than squeezing two columns.
    useInlineViewWhenSpaceIsLimited: true,
  })
  editor.setModel(models)
  let sideBySide = options.sideBySide ?? true
  const setSide = (on: boolean) => {
    sideBySide = on
    editor.updateOptions({ renderSideBySide: on })
  }
  const modified = editor.getModifiedEditor()
  const content = models.modified.onDidChangeContent(() => options.onChange?.(models.modified.getValue()))
  const fit = options.maxHeight ? fitHeight(mount, modified, options.maxHeight) : undefined
  const selection = () => {
    const s = modified.getSelection() ?? editor.getOriginalEditor().getSelection()
    return s && !s.isEmpty() ? models.modified.getValueInRange(s) : ""
  }
  const alive = () => !models.modified.isDisposed()
  return {
    value: () => models.modified.getValue(),
    setSides(original, modifiedText) {
      if (!alive()) return
      if (models.original.getValue() !== original) models.original.setValue(original)
      if (models.modified.getValue() !== modifiedText) models.modified.setValue(modifiedText)
    },
    setSideBySide: setSide,
    goToChange: (which) => editor.goToDiff(which === "next" ? "next" : "previous"),
    changes: () => editor.getLineChanges()?.length ?? 0,
    focus: () => modified.focus(),
    layout: () => editor.layout(),
    menu(): CodeMenuItem[] {
      return [
        { label: "Copy", disabled: selection() === "", run: () => void navigator.clipboard?.writeText(selection()) },
        { label: "Next change", run: () => editor.goToDiff("next") },
        { label: "Previous change", run: () => editor.goToDiff("previous") },
        { label: sideBySide ? "Inline" : "Side by side", run: () => setSide(!sideBySide) },
      ]
    },
    destroy() {
      content.dispose()
      fit?.dispose()
      editor.setModel(null)
      editor.dispose()
      models.original.dispose()
      models.modified.dispose()
      mounts.delete(mount)
    },
  }
}
