// A code editor in a view: it draws the kit's text area at once, then swaps in Monaco when the code module has
// loaded. Where Monaco can't load, the text area stays, so the text can always be read and changed. Right-click,
// long-press and the menu key open the kit's context menu, not Monaco's.

import { ContextMenu, TextArea } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onCleanup, onSettled, Show } from "solid-js"
import type { CodeMenuItem, CodeEditor as Editor } from "../code/api"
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
    () => [editor(), !!p.readOnly] as const,
    ([e, r]) => e?.setReadOnly(r),
  )

  return (
    <div class="rk-code" data-code={editor() ? "ready" : failed() ? "plain" : "loading"}>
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
