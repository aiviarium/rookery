// A rich-text field in a view: it draws the kit's text area at once, then swaps in the editor when its lazy module
// has loaded. Where the editor can't load, the text area stays, so the field always works.

import { longPress, type MenuItem, PointMenu, TextArea } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { createEffect, createSignal, onCleanup, onSettled, Show } from "solid-js"
import type { Collab, Features, Field, FieldMenuItem, ImageSource, MentionSource } from "../editor/api"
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
  const [menuAt, setMenuAt] = createSignal<{ x: number; y: number; items: MenuItem[]; back?: HTMLElement | null }>()

  // The field's menu at a point, in the kit's menu; an entry with a group opens that group in its place.
  const kitItems = (items: FieldMenuItem[], at: { x: number; y: number }, back: HTMLElement): MenuItem[] =>
    items.map((m) => ({
      label: m.items ? `${m.label}…` : m.label,
      ...(m.icon ? { icon: m.icon } : {}),
      ...(m.danger ? { danger: true } : {}),
      ...(m.disabled || (m.items && !m.items.length) ? { disabled: true } : {}),
      run: m.items ? () => setMenuAt({ ...at, items: kitItems(m.items!, at, back), back }) : () => m.run?.(),
    }))
  const menuLabel = () => `${p.label} actions`
  const openMenu = (f: Field, at: { x: number; y: number }) => {
    const items = f.menu(at)
    setMenuAt({ ...at, items: kitItems(items, at, f.view.dom), back: f.view.dom })
  }
  // The kit's menu opened at a point leaves focus where it was, which here is the text: keys would go on typing,
  // and Escape and the arrows would never reach the menu. It takes focus once it is drawn.
  createEffect(menuAt, (at) => {
    if (!at) return
    const doc = mount?.ownerDocument ?? document
    let tries = 0
    const focus = () => {
      const el = [...doc.querySelectorAll<HTMLElement>("[role=menu]")].find((m) => m.getAttribute("aria-label") === menuLabel())
      if (el) {
        el.focus()
        // Escape closes the menu and nothing else: the shell around would also take it as "go back".
        el.addEventListener("keydown", (e) => {
          if (e.key !== "Escape") return
          e.preventDefault()
          e.stopPropagation()
          setMenuAt(undefined)
        })
      } else if (tries++ < 10) requestAnimationFrame(focus)
    }
    requestAnimationFrame(focus)
  })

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
        // A right-click or a long press opens the field's menu, never the browser's.
        const onMenu = (e: MouseEvent) => {
          e.preventDefault()
          if (!menuAt()) openMenu(f, { x: e.clientX, y: e.clientY })
        }
        f.view.dom.addEventListener("contextmenu", onMenu)
        // Until the menu has taken focus, Escape in the text closes it too.
        const onEscape = (e: KeyboardEvent) => {
          if (e.key !== "Escape" || !menuAt()) return
          e.preventDefault()
          e.stopPropagation()
          setMenuAt(undefined)
        }
        f.view.dom.addEventListener("keydown", onEscape)
        const unPress = longPress(f.view.dom, (at) => openMenu(f, at))
        onCleanupField = () => {
          f.view.dom.removeEventListener("contextmenu", onMenu)
          f.view.dom.removeEventListener("keydown", onEscape)
          unPress()
        }
      })
      .catch(() => {
        if (!gone) setFailed(true)
      })
  })
  let onCleanupField = () => {}
  onCleanup(() => {
    gone = true
    onCleanupField()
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
      {/* A menu of its own for each opening, so a group opened from it doesn't wait on its closing. */}
      <Show when={menuAt()} keyed>
        {(at) => <PointMenu at={at} onClose={() => setMenuAt((cur) => (cur === at ? undefined : cur))} label={menuLabel()} />}
      </Show>
      <Show when={!field()}>
        <TextArea
          label={p.label}
          placeholder={p.placeholder}
          readOnly={p.readOnly || !failed()}
          value={p.value}
          onChange={(v) => {
            shown = v
            p.onChange?.(shown)
          }}
        />
      </Show>
    </div>
  )
}
