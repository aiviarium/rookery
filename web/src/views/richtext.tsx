// A rich-text field in a view: it draws the kit's text area at once, then swaps in the editor when its lazy module
// has loaded. Where the editor can't load, the text area stays, so the field always works.

import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onCleanup, onSettled, Show } from "solid-js"
import type { Collab, Features, Field, ImageSource, MentionSource } from "../editor/api"
import type { Ctx } from "./common"

export interface RichTextProps {
  ctx: Ctx
  /** The text, or Markdown with the markdown feature. A new value replaces what is shown, except with `collab`. */
  value: string
  onChange?: (value: string) => void
  placeholder?: string
  /** The accessible name. */
  label: string
  readOnly?: boolean
  features?: Features
  /** Who "@" offers, with the mentions feature. */
  mentions?: MentionSource
  /** Where the "/" menu's Image gets an image. */
  images?: ImageSource
  /** A shared document to edit instead of `value`, through the collab module; the field stays plain if it can't load. */
  collab?: Collab
}

export function RichText(p: RichTextProps): JSX.Element {
  const [field, setField] = createSignal<Field>()
  const [failed, setFailed] = createSignal(false)
  // The value this field last showed or reported, so a value that is only our own change echoed back is left alone.
  let shown = p.value
  let mount: HTMLDivElement | undefined
  let gone = false

  onSettled(() => {
    if (!p.ctx.editor || !mount) {
      setFailed(true)
      return
    }
    const collab = p.collab ? (p.ctx.collab?.() ?? Promise.reject(new Error("no collab module"))) : Promise.resolve(undefined)
    Promise.all([p.ctx.editor(), collab])
      .then(([m, c]) => {
        if (gone || !mount) return
        const f = m.createField(mount, {
          value: shown,
          label: p.label,
          placeholder: p.placeholder,
          readOnly: p.readOnly,
          features: p.features,
          mentions: p.mentions,
          images: p.images,
          collab: c && p.collab ? c.bind(p.collab) : undefined,
          onChange: (v) => {
            shown = v
            p.onChange?.(v)
          },
        })
        setField(() => f)
      })
      .catch(() => {
        if (!gone) setFailed(true)
      })
  })
  onCleanup(() => {
    gone = true
    field()?.destroy()
  })

  createEffect(
    () => [field(), p.value] as const,
    ([f, v]) => {
      // A shared document's content is the document's: a value from the view never replaces it.
      if (!f || v === shown || p.collab) return
      shown = v
      f.setValue(v)
    },
  )
  createEffect(
    () => [field(), !!p.readOnly] as const,
    ([f, r]) => f?.setReadOnly(r),
  )

  return (
    <div class="rk-richtext" data-richtext={field() ? "ready" : failed() ? "plain" : "loading"}>
      <div
        ref={(el: HTMLDivElement) => {
          mount = el
        }}
      />
      <Show when={!field()}>
        <textarea
          class="sp-input sp-input--area"
          aria-label={p.label}
          placeholder={p.placeholder}
          readonly={p.readOnly || !failed()}
          rows={4}
          value={p.value}
          onInput={(ev) => {
            shown = ev.currentTarget.value
            p.onChange?.(shown)
          }}
        />
      </Show>
    </div>
  )
}
