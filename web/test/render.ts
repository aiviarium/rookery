// Drawing the console's screens in happy-dom against the fake, through the module's real entry.

import type { Ui } from "@aiviarium/sparrow-client/ui"
import { root, uiFor } from "@aiviarium/sparrow-client/ui"
import type { JSX } from "@solidjs/web"
import { render } from "@solidjs/web"
import type { Component } from "solid-js"
import { createComponent, flush } from "solid-js"
import { Api } from "../src/api"
import type { Ctx } from "../src/views/common"
import { FakeRpc } from "./fake"

export const NS = "rookery.console"

/** A module host as the client's hull gives one, as far as uiFor reads it. */
export function fakeHost(facet = NS) {
  const disposers: (() => void)[] = []
  return {
    host: {
      module: { id: `${facet}.web`, facet },
      schema: { annotations: {} },
      onDispose: (f: () => void) => disposers.push(f),
    } as never,
    dispose: () => {
      for (const f of disposers.splice(0)) f()
    },
  }
}

export interface Drawn {
  el: HTMLElement
  ctx: Ctx
  fake: FakeRpc
  toasts: { title: string; tone?: string }[]
  dispose: () => void
}

/** The ui handle, with confirm and prompt answered by the test instead of a dialog. */
export function testUi(answers: { confirm?: boolean; prompt?: unknown } = {}) {
  const h = fakeHost()
  const ui = uiFor(h.host) as Ui
  const toasts: { title: string; tone?: string }[] = []
  Object.assign(ui, {
    confirm: async () => answers.confirm ?? true,
    prompt: async () => answers.prompt,
    toast: (o: { title: string; tone?: string }) => {
      toasts.push(o)
      return toasts.length
    },
  })
  return { ui, toasts, dispose: h.dispose }
}

export function draw(make: (ctx: Ctx) => Component<any>, props: Record<string, unknown> = {}, fake = new FakeRpc()): Drawn {
  const { ui, toasts, dispose } = testUi()
  const ctx: Ctx = { api: new Api(fake), ui, ns: NS }
  const el = document.createElement("div")
  document.body.appendChild(el)
  const C = make(ctx)
  const stop = render(() => C(props), el)
  flush()
  return {
    el,
    ctx,
    fake,
    toasts,
    dispose: () => {
      stop()
      el.remove()
      dispose()
    },
  }
}

/** Waits for the DOM to show something, flushing Solid as it goes. */
export async function until(cond: () => boolean, what: string, ms = 2000): Promise<void> {
  const end = Date.now() + ms
  for (;;) {
    flush()
    if (cond()) return
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`)
    await new Promise((r) => setTimeout(r, 5))
  }
}

export const text = (el: Element) => el.textContent ?? ""

/** The button with this text (the first). */
export function button(el: Element, label: string): HTMLButtonElement {
  const b = [...el.querySelectorAll("button")].find(
    (x) => (x.textContent ?? "").trim() === label || x.getAttribute("aria-label") === label,
  )
  if (!b) throw new Error(`no button "${label}" in: ${text(el).slice(0, 300)}`)
  return b as HTMLButtonElement
}

/** A switch or checkbox by its name: its aria-label, or the text of the label around it. */
export function namedSwitch(scope: ParentNode, name: string): HTMLElement | undefined {
  return [...scope.querySelectorAll<HTMLElement>("[role=switch], [role=checkbox], input[type=checkbox]:not([aria-hidden])")].find(
    (x) => x.getAttribute("aria-label") === name || (x.closest("label")?.textContent ?? "").trim() === name,
  )
}

/** Whether a switch or checkbox is on. */
export const isOn = (x: Element | undefined) =>
  x?.getAttribute("aria-checked") === "true" || (x instanceof HTMLInputElement && x.checked)

/** Flips a switch or checkbox by its name, as a click would. */
export function toggle(el: Element, label: string): HTMLElement {
  const i = namedSwitch(el, label)
  if (!i) throw new Error(`no switch "${label}" in: ${text(el).slice(0, 300)}`)
  i.click()
  return i
}

/** Sets an input or textarea by its label's text, as typing would. */
export function fill(scope: ParentNode, label: string, value: string): void {
  const labels = [...scope.querySelectorAll("label")]
  const l = labels.find((x) => (x.textContent ?? "").trim().startsWith(label))
  let input: HTMLInputElement | HTMLTextAreaElement | null = null
  if (l) {
    const id = l.getAttribute("for")
    input = (id ? document.getElementById(id) : l.querySelector("input,textarea")) as HTMLInputElement | null
  }
  if (!input) input = scope.querySelector(`[aria-label="${label}"], [name="${label}"]`) as HTMLInputElement | null
  if (!input) throw new Error(`no field "${label}"`)
  input.value = value
  input.dispatchEvent(new Event("input", { bubbles: true }))
  input.dispatchEvent(new Event("change", { bubbles: true }))
}

export { root }

/** Opens a menu by its button's label and picks an item, as a person would. */
export async function menuItem(el: Element, menu: string, item: string): Promise<void> {
  const trigger = [...el.querySelectorAll("button")].find((x) => x.getAttribute("aria-label") === menu)
  if (!trigger) throw new Error(`no menu "${menu}" in: ${text(el).slice(0, 300)}`)
  trigger.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }))
  trigger.click()
  const find = () =>
    [...document.body.querySelectorAll("[role=menuitem]")].find((x) => (x.textContent ?? "").trim() === item) as
      | HTMLElement
      | undefined
  await until(() => !!find(), `the menu item ${item}`)
  find()!.click()
  // The item runs once the menu has closed.
  await new Promise((r) => setTimeout(r, 5))
  flush()
}

/** A kit select by its name: the text of the label that names its trigger. */
export function selectNamed(scope: ParentNode, name: string): HTMLElement | undefined {
  return [...scope.querySelectorAll<HTMLElement>("[data-part=select]")].find((x) => {
    const by = x.getAttribute("aria-labelledby")
    return (by ? document.getElementById(by)?.textContent : x.getAttribute("aria-label"))?.trim() === name
  })
}

/** Opens a kit select by its name and picks the option with this text, as a person would. */
export async function choose(scope: ParentNode, name: string, option: string): Promise<void> {
  const trigger = selectNamed(scope, name)
  if (!trigger) throw new Error(`no select "${name}"`)
  trigger.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }))
  trigger.click()
  const find = () =>
    [...document.body.querySelectorAll<HTMLElement>("[role=option]")].find((x) => (x.textContent ?? "").trim() === option)
  await until(() => !!find(), `the option ${option}`)
  find()!.click()
  flush()
}

/** A place drawn with its layer, as a renderer draws it: the view, and the dialogs its actions open. */
export function placed(p: { view: Component; layer?: Component }): Component {
  return () => [createComponent(p.view, {}), p.layer ? createComponent(p.layer, {}) : null] as unknown as JSX.Element
}
