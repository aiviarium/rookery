// A code editor in a view: it draws the kit's text area at once, then swaps in Monaco when the code module has
// loaded. Where Monaco can't load, the text area stays, so the text can always be read and changed. Right-click,
// long-press and the menu key open the kit's context menu, not Monaco's.

import { CodeBlock, ContextMenu, TextArea } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onCleanup, onSettled, Show } from "solid-js"
import type { CodeMenuItem, DiffEditor, CodeEditor as Editor } from "../code/api"
import type { Ctx } from "./common"

export interface CodeEditorProps {
  ctx: Ctx
  /** The text. A new value replaces what is shown, unless it is the last one this editor reported. */
  value: string
  onChange?: (value: string) => void
  /** Ctrl/Cmd+S. */
  onSave?: (value: string) => void
  /** The accessible name. */
  label: string
  /** The file's path on its host, or just its name: the language comes from the extension. */
  path?: string
  /** A language id, when the path doesn't say. */
  language?: string
  readOnly?: boolean
  /** Monaco's own options over the defaults. */
  options?: Record<string, unknown>
  /** Code shown, not edited: read-only and quiet. */
  view?: boolean
  /** Sizes it to its text, up to this many pixels. */
  maxHeight?: number
  /** No frame of its own: it fills the surface it is on, which draws the edge. */
  bare?: boolean
  /** Called once Monaco's editor is drawn, which is when its services (and so language servers) are there. */
  onReady?: (editor: Editor) => void
}

export function CodeEditor(p: CodeEditorProps): JSX.Element {
  const [editor, setEditor] = createSignal<Editor>()
  const [failed, setFailed] = createSignal(false)
  const [items, setItems] = createSignal<CodeMenuItem[]>([])
  // The value this editor last showed or reported, so a value that is only our own change echoed back is left alone.
  let shown = p.value
  let mount: HTMLDivElement | undefined
  let gone = false

  onSettled(() => {
    if (!p.ctx.code || !mount) {
      setFailed(true)
      return
    }
    const at = mount
    p.ctx
      .code()
      .then((m) =>
        m.createEditor(at, {
          value: shown,
          label: p.label,
          path: p.path,
          language: p.language,
          readOnly: p.readOnly,
          options: p.options,
          view: p.view,
          maxHeight: p.maxHeight,
          onChange: (v) => {
            shown = v
            p.onChange?.(v)
          },
          onSave: (v) => p.onSave?.(v),
        }),
      )
      .then((e) => {
        if (gone) return e.destroy()
        setEditor(() => e)
        p.onReady?.(e)
      })
      .catch(() => {
        if (!gone) setFailed(true)
      })
    // The menu is made as it opens: what Cut, Paste and the language's actions can do depends on the caret.
    at.addEventListener("contextmenu", () => setItems(editor()?.menu() ?? []), true)
  })
  onCleanup(() => {
    gone = true
    editor()?.destroy()
  })

  createEffect(
    () => [editor(), p.value] as const,
    ([e, v]) => {
      if (!e || v === shown) return
      shown = v
      e.setValue(v)
    },
  )
  createEffect(
    () => [editor(), p.options] as const,
    ([e, o]) => {
      if (e && o) e.setOptions(o)
    },
  )
  createEffect(
    () => [editor(), !!p.readOnly] as const,
    ([e, r]) => e?.setReadOnly(r),
  )

  return (
    <div
      class="rk-code"
      data-code={editor() ? "ready" : failed() ? "plain" : "loading"}
      data-fit={p.maxHeight ? "" : undefined}
      data-bare={p.bare ? "" : undefined}
    >
      <ContextMenu items={items()} label="Editor actions">
        <div
          class="rk-code__mount"
          ref={(el: HTMLDivElement) => {
            mount = el
          }}
        />
      </ContextMenu>
      <Show when={!editor()}>
        <TextArea
          label={p.label}
          readOnly={p.readOnly || !failed()}
          value={p.value}
          onChange={(v) => {
            shown = v
            p.onChange?.(v)
          }}
        />
      </Show>
    </div>
  )
}

export interface CodeDiffProps {
  ctx: Ctx
  /** The text before and after. New ones replace what is shown. */
  original: string
  modified: string
  /** The accessible name. */
  label: string
  /** The file's path or name: the language comes from its extension. */
  path?: string
  language?: string
  /** Side by side (default) or inline. */
  sideBySide?: boolean
  /** Sizes it to its text, up to this many pixels. */
  maxHeight?: number
}

/**
 * A diff of two texts in Monaco, read-only. Where Monaco can't load, the changed text is shown without the
 * comparison, so the code can still be read. Right-click, long-press and the menu key open the kit's menu.
 */
export function CodeDiff(p: CodeDiffProps): JSX.Element {
  const [editor, setEditor] = createSignal<DiffEditor>()
  const [failed, setFailed] = createSignal(false)
  const [items, setItems] = createSignal<CodeMenuItem[]>([])
  let mount: HTMLDivElement | undefined
  let gone = false

  onSettled(() => {
    if (!p.ctx.code || !mount) {
      setFailed(true)
      return
    }
    const at = mount
    p.ctx
      .code()
      .then((m) =>
        m.createDiffEditor(at, {
          original: p.original,
          modified: p.modified,
          label: p.label,
          path: p.path,
          language: p.language,
          sideBySide: p.sideBySide,
          maxHeight: p.maxHeight,
        }),
      )
      .then((e) => {
        if (gone) return e.destroy()
        setEditor(() => e)
      })
      .catch(() => {
        if (!gone) setFailed(true)
      })
    at.addEventListener("contextmenu", () => setItems(editor()?.menu() ?? []), true)
  })
  onCleanup(() => {
    gone = true
    editor()?.destroy()
  })
  createEffect(
    () => [editor(), p.original, p.modified] as const,
    ([e, o, m]) => {
      e?.setSides(o, m)
    },
  )
  createEffect(
    () => [editor(), p.sideBySide ?? true] as const,
    ([e, s]) => {
      e?.setSideBySide(s)
    },
  )

  return (
    <div
      class="rk-code"
      data-code={editor() ? "ready" : failed() ? "plain" : "loading"}
      data-diff
      data-fit={p.maxHeight ? "" : undefined}
    >
      <ContextMenu items={items()} label="Diff actions">
        <div
          class="rk-code__mount"
          ref={(el: HTMLDivElement) => {
            mount = el
          }}
        />
      </ContextMenu>
      <Show when={!editor()}>
        <CodeBlock
          code={p.modified}
          language={p.language}
          title={p.path?.split("/").pop()}
          maxHeight={p.maxHeight ? `${p.maxHeight}px` : undefined}
        />
      </Show>
    </div>
  )
}
