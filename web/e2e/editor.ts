// The rich-text editor in real browsers: Chromium and WebKit, each at desktop size and as a 375x812 phone. It checks
// what happy-dom can't: typing, the caret and selection, composition input (IME), paste and copy, undo, and the
// Markdown shortcuts, against e2e/editor-page.ts served from this process.
//
// bun e2e/editor.ts [--shots] [--only=chromium|webkit]   (from web/; make web-editor-e2e)
// PLAYWRIGHT_CHROMIUM names Chromium. WEBKIT_LIBS is a directory of libraries Playwright's WebKit needs and the
// system lacks (on a distribution Playwright doesn't build for), put first on its library path.

import { chmodSync, mkdirSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { type Browser, type BrowserContextOptions, type BrowserType, chromium, type Page, webkit } from "playwright-core"
import { sharedProsemirror } from "../tools/shared"
import { solidTsx, webDir } from "../tools/solid"

const out = join(webDir, "e2e", "out")
mkdirSync(out, { recursive: true })
const shots = process.argv.includes("--shots")
const only = process.argv.find((a) => a.startsWith("--only="))?.slice(7)

// The page: the editor module's code bundled with its harness, on the kit's dark tokens.
const built = await Bun.build({ entrypoints: [join(webDir, "e2e", "editor-page.ts")], target: "browser", plugins: [solidTsx()] })
if (!built.success) {
  for (const l of built.logs) console.error(l)
  process.exit(1)
}
const js = await built.outputs[0]!.text()
// The collab module, built as tools/bundle.ts builds it: without ProseMirror, which it takes from the page's.
const collabBuilt = await Bun.build({
  entrypoints: [join(webDir, "src", "editor", "collab-module.ts")],
  target: "browser",
  format: "esm",
  external: ["@aiviarium/sparrow-client"],
  plugins: [solidTsx(), sharedProsemirror()],
})
if (!collabBuilt.success) {
  for (const l of collabBuilt.logs) console.error(l)
  process.exit(1)
}
const collabJs = await collabBuilt.outputs[0]!.text()
// The page draws with Sparrow's tokens, as the console does inside Sparrow's shell.
const tokens = await Bun.file(join(webDir, "e2e", "tokens.css")).text()
const html = `<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
${tokens}
body { margin:0; background:var(--sp-bg); color:var(--sp-text); font-family:var(--sp-font); font-size:var(--sp-fs-body); color-scheme:dark; }
main { max-width:640px; margin:0 auto; padding:16px; display:flex; flex-direction:column; gap:16px; }
.row { display:flex; flex-direction:column; gap:6px; }
</style></head><body class="sp-ui"><main></main><script type="module" src="/page.js"></script></body></html>`
const server = Bun.serve({
  port: 0,
  hostname: "127.0.0.1",
  fetch(req) {
    const path = new URL(req.url).pathname
    if (path === "/page.js") return new Response(js, { headers: { "content-type": "text/javascript" } })
    if (path === "/collab.js") return new Response(collabJs, { headers: { "content-type": "text/javascript" } })
    return new Response(html, { headers: { "content-type": "text/html" } })
  },
})
const url = `http://127.0.0.1:${server.port}/`

type Target = { name: string; type: BrowserType; ctx: BrowserContextOptions; phone: boolean }
const desktop: BrowserContextOptions = { viewport: { width: 1280, height: 800 } }
const phone: BrowserContextOptions = {
  viewport: { width: 375, height: 812 },
  deviceScaleFactor: 3,
  isMobile: true,
  hasTouch: true,
}
const targets: Target[] = [
  { name: "chromium desktop", type: chromium, ctx: desktop, phone: false },
  { name: "chromium phone", type: chromium, ctx: phone, phone: true },
  { name: "webkit desktop", type: webkit, ctx: desktop, phone: false },
  { name: "webkit phone", type: webkit, ctx: phone, phone: true },
].filter((t) => !only || t.name.startsWith(only))

// ---------------------------------------------------------------------------------------------------------------
// What a test reads from the page
// ---------------------------------------------------------------------------------------------------------------

const value = (page: Page, id: string) => page.evaluate((id) => (window as any).__fields[id].value() as string, id)
const changes = (page: Page, id: string) => page.evaluate((id) => (window as any).__changes[id] as string[], id)
const editor = (id: string) => `#${id} .rk-editor`

/** The editor's selection, and whether the DOM's selection is the same place. */
async function caret(page: Page, id: string) {
  // The browser reports a selection change after the key that made it; ProseMirror reads it then.
  await page.waitForTimeout(30)
  return page.evaluate((id) => {
    const f = (window as any).__fields[id]
    const { from, to } = f.view.state.selection
    const dom = getSelection()!
    const at = dom.rangeCount ? f.view.posAtDOM(dom.anchorNode!, dom.anchorOffset) : -1
    const head = dom.rangeCount ? f.view.posAtDOM(dom.focusNode!, dom.focusOffset) : -1
    return { from, to, domFrom: Math.min(at, head), domTo: Math.max(at, head), focused: f.view.hasFocus() }
  }, id)
}

/** Sets the field's value, focuses it, and puts the caret at the end. */
async function reset(page: Page, id: string, v = "") {
  await page.evaluate(
    ([id, v]) => {
      const f = (window as any).__fields[id!]
      f.setValue(v)
      ;(window as any).__changes[id!].length = 0
      f.focus()
      const sel = getSelection()!
      sel.selectAllChildren(f.view.dom)
      sel.collapseToEnd()
    },
    [id, v],
  )
  // ProseMirror reads the DOM selection when it changes; give it that event.
  await page.waitForTimeout(30)
}

/** Focuses a field as a person would: a click, or a tap on a phone. */
async function touch(page: Page, t: Target, id: string, where: "end" | "start" = "end") {
  const box = (await page.locator(editor(id)).boundingBox())!
  const x = where === "end" ? box.x + box.width - 12 : box.x + 12
  const y = where === "end" ? box.y + box.height - 12 : box.y + 12
  if (t.phone) await page.touchscreen.tap(x, y)
  else await page.mouse.click(x, y)
  await page.waitForTimeout(50)
}

/** A paste event with this data, as the clipboard would send it. */
async function paste(page: Page, id: string, data: Record<string, string>) {
  await page.waitForTimeout(30)
  await page.evaluate(
    ([id, data]) => {
      const dt = new DataTransfer()
      for (const [k, v] of Object.entries(data as Record<string, string>)) dt.setData(k, v)
      const ev = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true })
      document.querySelector(`#${id} .rk-editor`)!.dispatchEvent(ev)
    },
    [id, data] as const,
  )
}

/** What a copy of the selection puts on the clipboard. */
async function copy(page: Page, id: string) {
  return page.evaluate((id) => {
    const dt = new DataTransfer()
    const ev = new ClipboardEvent("copy", { clipboardData: dt, bubbles: true, cancelable: true })
    document.querySelector(`#${id} .rk-editor`)!.dispatchEvent(ev)
    return { text: dt.getData("text/plain"), html: dt.getData("text/html") }
  }, id)
}

/**
 * Composition as an input method does it, in the page: compositionstart, then each step replaces the text composed
 * so far (beforeinput and input of insertCompositionText, through the browser's own editing), then compositionend.
 * The same path in both engines; Chromium also gets its real IME below.
 */
async function composeInPage(page: Page, steps: string[]) {
  await page.evaluate(async (steps) => {
    const tick = () => new Promise((r) => setTimeout(r, 20))
    const target = document.activeElement as HTMLElement
    const sel = getSelection()!
    target.dispatchEvent(new CompositionEvent("compositionstart", { data: "", bubbles: true }))
    let composed = 0
    for (const s of steps) {
      // Select what was composed so far, so the step replaces it.
      if (composed) for (let i = 0; i < composed; i++) sel.modify("extend", "backward", "character")
      target.dispatchEvent(new CompositionEvent("compositionupdate", { data: s, bubbles: true }))
      document.execCommand("insertText", false, s)
      composed = s.length
      await tick()
    }
    target.dispatchEvent(new CompositionEvent("compositionend", { data: steps[steps.length - 1], bubbles: true }))
    await tick()
  }, steps)
  await page.waitForTimeout(60)
}

/** Chromium's own input-method path, through the DevTools protocol. */
async function composeIme(page: Page, steps: string[], commit: string) {
  const cdp = await page.context().newCDPSession(page)
  for (const s of steps) {
    await cdp.send("Input.imeSetComposition", { text: s, selectionStart: s.length, selectionEnd: s.length })
    await page.waitForTimeout(20)
  }
  await cdp.send("Input.insertText", { text: commit })
  await cdp.detach()
  await page.waitForTimeout(60)
}

/** The centre of the top-level block holding `text` in a field. */
async function blockCentre(page: Page, id: string, text: string) {
  const b = (await page
    .locator(`${editor(id)} > *`, { hasText: text })
    .first()
    .boundingBox())!
  return { x: b.x + b.width / 2, y: b.y + b.height / 2, top: b.y }
}

/** A finger dragging from one point to another: real touches in Chromium, touch pointer events in WebKit. */
async function fingerDrag(page: Page, t: Target, from: { x: number; y: number }, to: { x: number; y: number }) {
  const steps = 8
  if (t.type === chromium) {
    const cdp = await page.context().newCDPSession(page)
    const at = (x: number, y: number) => [{ x, y, id: 1 }]
    await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: at(from.x, from.y) })
    for (let i = 1; i <= steps; i++) {
      const k = i / steps
      await cdp.send("Input.dispatchTouchEvent", {
        type: "touchMove",
        touchPoints: at(from.x + (to.x - from.x) * k, from.y + (to.y - from.y) * k),
      })
      await page.waitForTimeout(16)
    }
    await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
    await cdp.detach()
  } else {
    await page.evaluate(
      async ([from, to, steps]) => {
        const target = document.elementFromPoint(from!.x, from!.y)!
        const fire = (type: string, x: number, y: number) =>
          target.dispatchEvent(
            new PointerEvent(type, {
              pointerId: 7,
              pointerType: "touch",
              isPrimary: true,
              clientX: x,
              clientY: y,
              bubbles: true,
              cancelable: true,
            }),
          )
        fire("pointerdown", from!.x, from!.y)
        for (let i = 1; i <= (steps as number); i++) {
          const k = i / (steps as number)
          fire("pointermove", from!.x + (to!.x - from!.x) * k, from!.y + (to!.y - from!.y) * k)
          await new Promise((r) => setTimeout(r, 16))
        }
        fire("pointerup", to!.x, to!.y)
      },
      [from, to, steps] as const,
    )
  }
  await page.waitForTimeout(50)
}

function eq<T>(got: T, want: T, what: string) {
  if (JSON.stringify(got) !== JSON.stringify(want))
    throw new Error(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`)
}

// ---------------------------------------------------------------------------------------------------------------
// The tests
// ---------------------------------------------------------------------------------------------------------------

type Test = { name: string; skip?: (t: Target) => string | undefined; run: (page: Page, t: Target) => Promise<void> }

const tests: Test[] = [
  {
    name: "it is a labelled, spellchecked textbox that fits a phone",
    async run(page, t) {
      const box = page.locator(editor("plain"))
      eq(await box.getAttribute("role"), "textbox", "role")
      eq(await box.getAttribute("spellcheck"), "true", "spellcheck")
      eq(await page.getByRole("textbox", { name: "Plain" }).count(), 1, "named by its label")
      const style = await box.evaluate((el) => {
        const s = getComputedStyle(el)
        return { size: Number.parseFloat(s.fontSize), height: el.getBoundingClientRect().height }
      })
      if (style.height < 44) throw new Error(`the field is ${style.height}px high, under a 44px touch target`)
      // At 16px a phone doesn't zoom the page when the field takes focus.
      if (t.phone && style.size < 16) throw new Error(`the text is ${style.size}px on a phone`)
      const width = await page.evaluate(() => document.documentElement.scrollWidth)
      if (width > (t.ctx.viewport?.width ?? 0)) throw new Error(`the page scrolls sideways: ${width}px`)
    },
  },
  {
    name: "a click or tap focuses it with the caret where it lands",
    async run(page, t) {
      await page.evaluate(() => (window as any).__fields.plain.setValue("hello"))
      await touch(page, t, "plain", "end")
      const c = await caret(page, "plain")
      if (!c.focused) throw new Error("not focused")
      eq([c.from, c.to], [6, 6], "the caret after the text")
      eq([c.domFrom, c.domTo], [6, 6], "the DOM caret")
      await page.keyboard.type(" there")
      eq(await value(page, "plain"), "hello there", "typed at the caret")
    },
  },
  {
    name: "typing, Enter and Backspace",
    async run(page) {
      await reset(page, "plain")
      await page.keyboard.type("one")
      await page.keyboard.press("Enter")
      await page.keyboard.press("Enter")
      await page.keyboard.type("two")
      eq(await value(page, "plain"), "one\n\ntwo", "lines")
      await page.keyboard.press("Home")
      await page.keyboard.press("Backspace")
      eq(await value(page, "plain"), "one\ntwo", "Backspace joins lines")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [6, 6], "the caret at the join")
      eq((await changes(page, "plain")).at(-1), "one\ntwo", "onChange")
    },
  },
  {
    name: "the caret moves by character, word and line, and Shift selects",
    async run(page) {
      await reset(page, "plain", "alpha beta")
      await page.keyboard.press("ArrowLeft")
      await page.keyboard.press("ArrowLeft")
      await page.keyboard.type("X")
      eq(await value(page, "plain"), "alpha beXta", "ArrowLeft")
      await page.keyboard.press("Home")
      await page.keyboard.type(">")
      eq(await value(page, "plain"), ">alpha beXta", "Home")
      await page.keyboard.press("End")
      await page.keyboard.press("Shift+ArrowLeft")
      await page.keyboard.press("Shift+ArrowLeft")
      let c = await caret(page, "plain")
      eq([c.from, c.to, c.domFrom, c.domTo], [11, 13, 11, 13], "Shift+ArrowLeft selects two characters")
      await page.keyboard.type("x")
      eq(await value(page, "plain"), ">alpha beXx", "typing replaces the selection")
      await page.keyboard.press("Control+ArrowLeft")
      c = await caret(page, "plain")
      eq(c.from, 8, "Control+ArrowLeft goes to the word's start")
      await page.keyboard.press("ControlOrMeta+a")
      await page.keyboard.type("all new")
      eq(await value(page, "plain"), "all new", "select all and type")
    },
  },
  {
    name: "ArrowUp and ArrowDown move between lines",
    async run(page) {
      await reset(page, "plain", "first\nsecond")
      await page.keyboard.press("ArrowUp")
      await page.keyboard.type("^")
      const v = await value(page, "plain")
      if (!v.startsWith("first") || v.split("\n")[0]!.length !== 6) throw new Error(`ArrowUp: ${JSON.stringify(v)}`)
      await page.keyboard.press("ArrowDown")
      await page.keyboard.type("v")
      if ((await value(page, "plain")).split("\n")[1]!.length !== 7) throw new Error(`ArrowDown: ${await value(page, "plain")}`)
    },
  },
  {
    name: "undo and redo",
    async run(page) {
      await reset(page, "plain", "start")
      await page.keyboard.type(" more")
      eq(await value(page, "plain"), "start more", "typed")
      await page.keyboard.press("ControlOrMeta+z")
      eq(await value(page, "plain"), "start", "undo")
      await page.keyboard.press("ControlOrMeta+Shift+z")
      eq(await value(page, "plain"), "start more", "redo")
      await page.keyboard.press("ControlOrMeta+z")
      await page.keyboard.press("ControlOrMeta+y")
      eq(await value(page, "plain"), "start more", "redo with y")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [11, 11], "the caret after redo")
    },
  },
  {
    name: "plain text pastes as lines, keeping empty ones, at the caret",
    async run(page) {
      await reset(page, "plain", "ab")
      await page.keyboard.press("ArrowLeft")
      await paste(page, "plain", { "text/plain": "1\n\n2" })
      eq(await value(page, "plain"), "a1\n\n2b", "pasted")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [8, 8], "the caret after the paste")
      await page.keyboard.press("ControlOrMeta+z")
      eq(await value(page, "plain"), "ab", "undo the paste")
    },
  },
  {
    name: "a plain field takes pasted HTML as its text",
    async run(page) {
      await reset(page, "plain")
      await paste(page, "plain", {
        "text/html": "<h1>Title</h1><p><b>bold</b> <a href='javascript:alert(1)'>x</a></p><ul><li>item</li></ul>",
        "text/plain": "Title\nbold x\nitem",
      })
      eq(await value(page, "plain"), "Title\nbold x\nitem", "the text only")
      eq(
        await page
          .locator(`${editor("plain")} b, ${editor("plain")} strong, ${editor("plain")} a, ${editor("plain")} h1`)
          .count(),
        0,
        "no markup",
      )
    },
  },
  {
    name: "a rich field keeps pasted formatting and drops script links",
    async run(page) {
      await reset(page, "rich")
      await paste(page, "rich", {
        "text/html":
          "<h2>Title</h2><p><strong>bold</strong> and <a href='javascript:alert(1)'>bad</a> <a href='https://example.com'>good</a></p>",
        "text/plain": "Title\nbold and bad good",
      })
      eq(await value(page, "rich"), "## Title\n\n**bold** and bad [good](https://example.com)", "pasted")
    },
  },
  {
    name: "a rich field reads pasted plain text as Markdown",
    async run(page) {
      await reset(page, "rich", "before")
      await page.keyboard.type(" ")
      await paste(page, "rich", { "text/plain": "**bold** text" })
      eq(await value(page, "rich"), "before **bold** text", "inline Markdown joins the line")
      await reset(page, "rich")
      await paste(page, "rich", { "text/plain": "# Head\n\n- a\n- b" })
      eq(await value(page, "rich"), "# Head\n\n- a\n- b", "blocks")
    },
  },
  {
    name: "copy puts text, or Markdown, and HTML on the clipboard",
    async run(page) {
      await reset(page, "plain", "one\ntwo")
      await page.keyboard.press("ControlOrMeta+a")
      eq((await copy(page, "plain")).text, "one\ntwo", "plain text")
      await reset(page, "rich", "**bold** word")
      await page.keyboard.press("ControlOrMeta+a")
      const c = await copy(page, "rich")
      eq(c.text, "**bold** word", "Markdown")
      if (!c.html.includes("<strong>bold</strong>")) throw new Error(`HTML: ${c.html}`)
    },
  },
  {
    name: "composition commits once, with the caret after it",
    async run(page) {
      await reset(page, "plain", "a")
      await composeInPage(page, ["に", "にほ", "日本"])
      eq(await value(page, "plain"), "a日本", "composed")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [4, 4], "the caret after the composed text")
      await page.keyboard.type("!")
      eq(await value(page, "plain"), "a日本!", "typing after it")
      await page.keyboard.press("ControlOrMeta+z")
      if ((await value(page, "plain")).includes("!")) throw new Error("undo kept the typed text")
    },
  },
  {
    name: "composition as a phone keyboard does it, word by word, with a correction",
    async run(page) {
      await reset(page, "plain", "")
      await composeInPage(page, ["h", "he", "hel", "hell", "hello"])
      await page.keyboard.type(" ")
      await composeInPage(page, ["w", "wo", "wor", "wo", "wom"])
      eq(await value(page, "plain"), "hello wom", "composed words")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [10, 10], "the caret at the end")
    },
  },
  {
    name: "composition inside bold text keeps the mark and the text whole",
    async run(page) {
      await reset(page, "rich", "**ab**")
      await page.keyboard.press("ArrowLeft")
      await composeInPage(page, ["か", "漢"])
      eq(await value(page, "rich"), "**a漢b**", "composed inside the mark")
    },
  },
  {
    name: "Chromium's input method commits once",
    skip: (t) => (t.type === chromium ? undefined : "the DevTools protocol's IME is Chromium's"),
    async run(page) {
      await reset(page, "plain", "x")
      await composeIme(page, ["に", "にほ", "にほん"], "日本")
      eq(await value(page, "plain"), "x日本", "committed")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [4, 4], "the caret after the commit")
      await reset(page, "rich", "")
      await composeIme(page, ["#"], "#")
      await page.keyboard.type(" Head")
      eq(await value(page, "rich"), "# Head", "a shortcut typed through the IME")
    },
  },
  {
    name: "Markdown shortcuts as you type, and Backspace takes one back",
    async run(page) {
      await reset(page, "rich")
      await page.keyboard.type("# Title")
      await page.keyboard.press("Enter")
      await page.keyboard.type("some **bold** and `code`")
      await page.keyboard.press("Enter")
      await page.keyboard.type("- one")
      await page.keyboard.press("Enter")
      await page.keyboard.type("two")
      eq(await value(page, "rich"), "# Title\n\nsome **bold** and `code`\n\n- one\n- two", "formatted")
      eq(await page.locator(`${editor("rich")} h1`).innerText(), "Title", "drawn as a heading")
      await reset(page, "rich")
      await page.keyboard.type("> ")
      await page.keyboard.press("Backspace")
      eq(await value(page, "rich"), "\\> ", "Backspace undoes the quote")
    },
  },
  {
    name: "formatting keys",
    async run(page) {
      await reset(page, "rich", "word")
      await page.keyboard.press("ControlOrMeta+a")
      await page.keyboard.press("ControlOrMeta+b")
      eq(await value(page, "rich"), "**word**", "bold")
      await page.keyboard.press("ControlOrMeta+b")
      eq(await value(page, "rich"), "word", "bold off")
      await page.keyboard.press("ControlOrMeta+Alt+2")
      eq(await value(page, "rich"), "## word", "heading")
    },
  },
  {
    name: "Tab leaves the field outside a list, and indents inside one",
    skip: (t) => (t.phone ? "a phone keyboard has no Tab" : undefined),
    async run(page) {
      await reset(page, "rich", "text")
      await page.keyboard.press("Tab")
      if (await page.evaluate(() => (window as any).__fields.rich.view.hasFocus())) throw new Error("Tab stayed in the field")
      await reset(page, "rich", "- a\n- b")
      await page.keyboard.press("Tab")
      eq(await value(page, "rich"), "- a\n  - b", "indented")
    },
  },
  {
    name: "the placeholder shows while empty and is never text",
    async run(page) {
      await reset(page, "plain", "")
      const ph = page.locator(`${editor("plain")} [data-placeholder]`)
      eq(await ph.count(), 1, "shown")
      const c = await caret(page, "plain")
      eq([c.from, c.domFrom], [1, 1], "the caret at the start")
      await page.keyboard.type("x")
      eq(await value(page, "plain"), "x", "the placeholder isn't in the value")
      eq(await ph.count(), 0, "gone once there is text")
    },
  },
  {
    name: "@ opens the people list by the caret, or as a sheet on a phone",
    async run(page, t) {
      await reset(page, "mentions")
      await page.keyboard.type("Ask @ad")
      const list = page.getByRole("listbox", { name: "People" })
      // The rows for "a" stay up until the search for "ad" is back.
      await page.locator("[role=listbox][aria-label=People]:not([hidden]):not([aria-busy])").waitFor()
      await list.getByRole("option", { name: /Ada Lovelace/ }).waitFor()
      eq(await list.getByRole("option").count(), 1, "one match")
      eq(await page.locator(editor("mentions")).getAttribute("aria-expanded"), "true", "the field says the list is open")
      const box = (await list.boundingBox())!
      const field = (await page.locator(editor("mentions")).boundingBox())!
      const vw = t.ctx.viewport!.width
      const vh = t.ctx.viewport!.height
      if (t.phone) {
        if (Math.abs(box.x) > 1 || Math.abs(box.width - vw) > 1)
          throw new Error(`the sheet is not full width: ${JSON.stringify(box)}`)
        if (Math.abs(box.y + box.height - vh) > 2) throw new Error(`the sheet is not at the bottom: ${JSON.stringify(box)}`)
        const row = (await list.getByRole("option").first().boundingBox())!
        if (row.height < 44) throw new Error(`a row is ${row.height}px high`)
      } else if (box.y < field.y || box.y > field.y + field.height + 8)
        throw new Error(`the list is not under the caret: ${JSON.stringify(box)}`)
      await page.waitForFunction(() => document.querySelector(".rk-suggest img") !== null)
      await page.keyboard.press("Escape")
      await list.waitFor({ state: "hidden" })
      eq(await value(page, "mentions"), "Ask @ad", "Escape leaves the text")
    },
  },
  {
    name: "the keys pick a person, and undo takes the mention back",
    async run(page) {
      await reset(page, "mentions")
      await page.keyboard.type("@a")
      const list = page.getByRole("listbox", { name: "People" })
      await list.getByRole("option", { name: /Alan/ }).waitFor()
      await page.keyboard.press("ArrowDown")
      eq(
        await list
          .locator("[aria-selected=true]")
          .innerText()
          .then((s) => s.includes("Alan")),
        true,
        "ArrowDown selects Alan",
      )
      await page.keyboard.press("Enter")
      await page.keyboard.type("can help")
      eq(await value(page, "mentions"), "[Alan Turing](user://fedcba9876543210fedcba9876543210) can help", "mentioned")
      eq(await page.locator(`${editor("mentions")} .rk-mention`).innerText(), "@Alan Turing", "drawn as a mention")
      await list.waitFor({ state: "hidden" })
      await page.keyboard.press("ControlOrMeta+z")
      await page.keyboard.press("ControlOrMeta+z")
      eq(await value(page, "mentions"), "@a", "undo")
    },
  },
  {
    name: "a click or tap on a person picks them and keeps the keyboard up",
    async run(page, t) {
      await reset(page, "mentions")
      await page.keyboard.type("@lov")
      const opt = page.getByRole("listbox", { name: "People" }).getByRole("option", { name: /Ada/ })
      await opt.waitFor()
      const b = (await opt.boundingBox())!
      if (t.phone) await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2)
      else await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2)
      await page.waitForTimeout(50)
      eq(await value(page, "mentions"), "[Ada Lovelace](user://0123456789abcdef0123456789abcdef) ", "picked")
      const c = await caret(page, "mentions")
      if (!c.focused) throw new Error("the field lost focus")
      eq([c.from, c.domFrom], [3, 3], "the caret after the mention and its space")
    },
  },
  {
    name: "Backspace removes a mention whole",
    async run(page) {
      await reset(page, "mentions", "Hi [Ada](user://0123456789abcdef0123456789abcdef)")
      await page.keyboard.press("Backspace")
      eq(await value(page, "mentions"), "Hi ", "gone")
    },
  },
  {
    name: "a name composed through an input method finds the person",
    async run(page) {
      await reset(page, "mentions")
      await page.keyboard.type("@")
      await composeInPage(page, ["あ", "あい"])
      const opt = page.getByRole("listbox", { name: "People" }).getByRole("option", { name: /あいこ/ })
      await opt.waitFor()
      await page.keyboard.press("Enter")
      eq(await value(page, "mentions"), "[あいこ](user://00000000000000000000000000000003) ", "picked")
    },
  },
  {
    name: "no list for an @ inside a word",
    async run(page) {
      await reset(page, "mentions")
      await page.keyboard.type("ada@lovelace")
      await page.waitForTimeout(80)
      eq(await page.getByRole("listbox", { name: "People" }).isVisible(), false, "closed")
    },
  },
  {
    name: "/ opens the block menu; a word narrows it and the keys pick",
    async run(page, t) {
      await reset(page, "blocks")
      await page.keyboard.type("/")
      const list = page.getByRole("listbox", { name: "Blocks" })
      await list.waitFor()
      if (t.phone) {
        const box = (await list.boundingBox())!
        if (Math.abs(box.width - t.ctx.viewport!.width) > 1)
          throw new Error(`the sheet is not full width: ${JSON.stringify(box)}`)
      }
      await page.keyboard.type("head")
      eq(await list.getByRole("option").count(), 3, "three headings")
      await page.keyboard.press("ArrowDown")
      await page.keyboard.press("Enter")
      await list.waitFor({ state: "hidden" })
      await page.keyboard.type("Plan")
      eq(await value(page, "blocks"), "## Plan", "a heading")
      await page.keyboard.press("ControlOrMeta+z")
      await page.keyboard.press("ControlOrMeta+z")
      eq(await value(page, "blocks"), "/head", "undo takes the block back")
    },
  },
  {
    name: "a tap or click on Table makes one, and Tab moves through its cells",
    async run(page, t) {
      await reset(page, "blocks")
      await page.keyboard.type("/")
      const opt = page.getByRole("listbox", { name: "Blocks" }).getByRole("option", { name: "Table" })
      await opt.scrollIntoViewIfNeeded()
      const b = (await opt.boundingBox())!
      if (t.phone) await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2)
      else await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2)
      await page.waitForTimeout(50)
      await page.keyboard.type("a")
      await page.keyboard.press("Tab")
      await page.keyboard.type("b")
      eq((await value(page, "blocks")).split("\n").slice(0, 2), ["| a | b |   |", "| --- | --- | --- |"], "a table")
      const c = await caret(page, "blocks")
      if (!c.focused) throw new Error("the field lost focus")
    },
  },
  {
    name: "a wide table scrolls inside the field, not the page",
    async run(page) {
      const cols = Array.from({ length: 8 }, (_, i) => `column ${i + 1}`)
      await reset(page, "blocks", `| ${cols.join(" | ")} |\n| ${cols.map(() => "---").join(" | ")} |\n| ${cols.join(" | ")} |`)
      const m = await page.evaluate(() => {
        const w = document.querySelector("#blocks .tableWrapper") as HTMLElement
        return { inner: w.scrollWidth, outer: w.clientWidth, page: document.documentElement.scrollWidth, vw: innerWidth }
      })
      if (!(m.inner > m.outer)) throw new Error(`the table doesn't scroll: ${JSON.stringify(m)}`)
      if (m.page > m.vw) throw new Error(`the page scrolls sideways: ${JSON.stringify(m)}`)
    },
  },
  {
    name: "[] starts a to-do; a tap or click on its box ticks it and keeps the caret",
    async run(page, t) {
      await reset(page, "blocks")
      await page.keyboard.type("[] milk")
      await page.keyboard.press("Enter")
      await page.keyboard.type("eggs")
      eq(await value(page, "blocks"), "- [ ] milk\n- [ ] eggs", "two to-dos")
      const box = page.locator("#blocks .rk-task__box").first()
      const b = (await box.boundingBox())!
      if (t.phone && (b.width < 36 || b.height < 36)) throw new Error(`the box is ${b.width}x${b.height}`)
      if (t.phone) await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2)
      else await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2)
      await page.waitForTimeout(50)
      eq(await value(page, "blocks"), "- [x] milk\n- [ ] eggs", "ticked")
      await page.keyboard.press("ControlOrMeta+Enter")
      eq(await value(page, "blocks"), "- [x] milk\n- [x] eggs", "Mod-Enter ticks the caret's to-do")
    },
  },
  {
    name: "Image from address puts in the picture its source gives",
    async run(page) {
      await reset(page, "blocks", "Look:")
      await page.keyboard.press("Enter")
      await page.keyboard.type("/image f")
      await page.getByRole("option", { name: "Image from address" }).waitFor()
      await page.keyboard.press("Enter")
      await page.locator("#blocks figure.rk-image img").waitFor()
      eq((await value(page, "blocks")).startsWith("Look:\n\n![dot](data:image/png;base64,"), true, "an image block")
      await page.keyboard.type("after")
      eq((await value(page, "blocks")).endsWith(")\n\nafter"), true, "typing goes on below it")
    },
  },
  {
    name: "Image opens the file chooser and puts in the uploaded picture",
    async run(page) {
      await reset(page, "blocks", "Look:")
      await page.keyboard.press("Enter")
      await page.keyboard.type("/image")
      await page.locator(".rk-suggest:not([hidden]) [aria-selected=true][data-key=image]").waitFor()
      const chooser = page.waitForEvent("filechooser", { timeout: 10000 })
      await page.keyboard.press("Enter")
      const fc = await chooser
      eq(fc.isMultiple(), true, "several files at once")
      await fc.setFiles({ name: "garden.png", mimeType: "image/png", buffer: Buffer.from("png") })
      await page.locator("#blocks figure.rk-image img[src^='data:image/png']").waitFor()
      const v = await value(page, "blocks")
      if (!/^Look:\n\n!\[garden\]\(\/blobs\/b\d+\)/.test(v)) throw new Error(`the value is ${JSON.stringify(v)}`)
    },
  },
  {
    name: "a pasted image file is uploaded and drawn from its blob",
    async run(page) {
      await reset(page, "blocks", "Pasted:")
      await page.waitForTimeout(30)
      await page.evaluate(() => {
        const dt = new DataTransfer()
        dt.items.add(new File([new Uint8Array([1, 2, 3])], "shot.png", { type: "image/png" }))
        const ev = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true })
        document.querySelector("#blocks .rk-editor")!.dispatchEvent(ev)
      })
      await page.locator("#blocks figure.rk-image img[src^='data:image/png']").waitFor()
      const v = await value(page, "blocks")
      if (!/^Pasted:\n\n!\[shot\]\(\/blobs\/b\d+\)/.test(v)) throw new Error(`the value is ${JSON.stringify(v)}`)
      eq((await page.evaluate(() => (window as any).__uploads as string[])).at(-1), "shot.png", "uploaded")
    },
  },
  {
    name: "a / inside a word opens no menu",
    async run(page) {
      await reset(page, "blocks")
      await page.keyboard.type("and/or")
      await page.waitForTimeout(50)
      eq(await page.getByRole("listbox", { name: "Blocks" }).isVisible(), false, "closed")
      eq(await value(page, "blocks"), "and/or", "text")
    },
  },
  {
    name: "the mouse drags a block by its handle",
    skip: (t) => (t.phone ? "a phone has no mouse to hover with" : undefined),
    async run(page) {
      await reset(page, "blocks", "one\n\ntwo\n\nthree")
      const three = await blockCentre(page, "blocks", "three")
      await page.mouse.move(three.x, three.y)
      const handle = page.locator("#blocks .rk-drag-handle")
      await handle.waitFor()
      const h = (await handle.boundingBox())!
      if (Math.abs(h.y + h.height / 2 - three.y) > 6) throw new Error(`the handle is not beside the block: ${JSON.stringify(h)}`)
      const one = await blockCentre(page, "blocks", "one")
      await page.mouse.move(h.x + h.width / 2, h.y + h.height / 2)
      await page.mouse.down()
      await page.mouse.move(h.x + h.width / 2, one.top + 2, { steps: 6 })
      eq(await page.locator("#blocks .rk-drag-line").isVisible(), true, "a line shows where it lands")
      await page.mouse.up()
      eq(await value(page, "blocks"), "three\n\none\n\ntwo", "moved to the top")
      await page.keyboard.press("ControlOrMeta+z")
      eq(await value(page, "blocks"), "one\n\ntwo\n\nthree", "undo puts it back")
    },
  },
  {
    name: "a finger drags the caret's block by its handle",
    skip: (t) => (t.phone ? undefined : "the touch handle follows the caret on a phone"),
    async run(page, t) {
      await reset(page, "blocks", "one\n\ntwo\n\nthree")
      const one = await blockCentre(page, "blocks", "one")
      await page.touchscreen.tap(one.x, one.y)
      const handle = page.locator("#blocks .rk-drag-handle")
      await handle.waitFor()
      const h = (await handle.boundingBox())!
      if (h.height < 44 || h.width < 24) throw new Error(`the handle is ${h.width}x${h.height}`)
      const three = await blockCentre(page, "blocks", "three")
      const scroll = await page.evaluate(() => scrollY)
      await fingerDrag(page, t, { x: h.x + h.width / 2, y: h.y + h.height / 2 }, { x: h.x + h.width / 2, y: three.y + 8 })
      eq(await value(page, "blocks"), "two\n\nthree\n\none", "moved to the bottom")
      eq(await page.evaluate(() => scrollY), scroll, "the page didn't scroll")
      const c = await caret(page, "blocks")
      if (!c.focused) throw new Error("the field lost focus")
    },
  },
  {
    name: "Mod-Shift-Up and Down move the caret's block",
    async run(page) {
      await reset(page, "blocks", "one\n\n- [ ] a\n- [ ] b\n\nthree")
      await page.keyboard.press("ControlOrMeta+Shift+ArrowUp")
      eq(await value(page, "blocks"), "one\n\nthree\n\n- [ ] a\n- [ ] b", "up past the list")
      await page.keyboard.press("ControlOrMeta+Shift+ArrowDown")
      eq(await value(page, "blocks"), "one\n\n- [ ] a\n- [ ] b\n\nthree", "back down")
      await page.keyboard.press("ArrowUp")
      await page.keyboard.press("ControlOrMeta+Shift+ArrowUp")
      eq(await value(page, "blocks"), "one\n\n- [ ] b\n- [ ] a\n\nthree", "a to-do moves inside its list")
    },
  },
  {
    name: "two fields on one shared document see each other's typing",
    async run(page) {
      await reset(page, "shared0")
      await page.keyboard.type("Hello from Ada")
      await page.waitForTimeout(50)
      eq(await value(page, "shared1"), "Hello from Ada", "the other field has it")
      await page.locator(editor("shared1")).click()
      await page.keyboard.press("ControlOrMeta+End")
      await page.keyboard.type(", and Alan")
      await page.waitForTimeout(50)
      eq(await value(page, "shared0"), "Hello from Ada, and Alan", "and back")
    },
  },
  {
    name: "the other person's caret shows with their name",
    async run(page) {
      await reset(page, "shared0", "Shared notes")
      await page.waitForTimeout(80)
      const mark = page.locator(`${editor("shared1")} .rk-collab-caret`)
      await mark.waitFor()
      eq(await mark.innerText(), "Ada", "named")
    },
  },
  {
    name: "undo on a shared document takes back only one's own typing",
    async run(page) {
      await reset(page, "shared0")
      // Yjs groups changes within half a second into one undo step: the reset is one of its own.
      await page.waitForTimeout(600)
      await page.keyboard.type("mine")
      await page.waitForTimeout(600)
      await page.evaluate(() => {
        const v = (window as any).__fields.shared1.view
        v.dispatch(v.state.tr.insertText(" theirs", v.state.doc.content.size - 1))
      })
      await page.waitForTimeout(50)
      await page.locator(editor("shared0")).focus()
      await page.keyboard.press("ControlOrMeta+z")
      await page.waitForTimeout(50)
      eq(await value(page, "shared0"), " theirs", "only mine is gone")
      eq(await value(page, "shared1"), " theirs", "the other field agrees")
    },
  },
  {
    name: "a read-only field doesn't change",
    async run(page, t) {
      await touch(page, t, "readonly")
      await page.keyboard.type("nope")
      await paste(page, "readonly", { "text/plain": "nope" })
      eq(await value(page, "readonly"), "Can't touch this", "unchanged")
    },
  },
]

// ---------------------------------------------------------------------------------------------------------------

/**
 * With WEBKIT_LIBS, WebKit starts through a wrapper that puts those libraries on its path: Playwright's own
 * wrapper sets the path to its bundle alone. Playwright's check of the host's libraries is skipped, since it
 * looks without them.
 */
function webkitWithLibs(): string | undefined {
  const libs = process.env.WEBKIT_LIBS
  if (!libs) return undefined
  process.env.PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS = "1"
  const wpe = join(dirname(webkit.executablePath()), "minibrowser-wpe")
  const file = join(out, "webkit-run.sh")
  writeFileSync(
    file,
    [
      "#!/bin/sh",
      `export WEBKIT_EXEC_PATH="${wpe}/bin" WEBKIT_INJECTED_BUNDLE_PATH="${wpe}/lib" WEBKIT_INSPECTOR_RESOURCES_PATH="${wpe}/share"`,
      `export LD_LIBRARY_PATH="${wpe}/lib:${wpe}/sys/lib:${libs}" WEBKIT_FORCE_COMPLEX_TEXT=1`,
      `exec "${wpe}/bin/MiniBrowser" "$@"`,
      "",
    ].join("\n"),
  )
  chmodSync(file, 0o755)
  return file
}
const webkitPath = webkitWithLibs()

const t0 = Date.now()
let failed = 0
let passed = 0
for (const t of targets) {
  let browser: Browser
  try {
    browser = await t.type.launch({
      headless: true,
      executablePath: t.type === chromium ? process.env.PLAYWRIGHT_CHROMIUM || undefined : webkitPath,
    })
  } catch (e) {
    console.log(`FAIL ${t.name}: the browser didn't start: ${String(e).slice(0, 1500)}`)
    failed++
    continue
  }
  const ctx = await browser.newContext(t.ctx)
  const page = await ctx.newPage()
  // Playwright turns on file chooser interception when the first listener is added, without waiting for it; a
  // listener for the page's whole life has it on before any test presses a key that opens a chooser.
  page.on("filechooser", () => {})
  const errors: string[] = []
  page.on("pageerror", (e) => errors.push(e.message))
  page.setDefaultTimeout(5000)
  await page.goto(url)
  await page.locator(editor("shared1")).waitFor()
  for (const test of tests) {
    const why = test.skip?.(t)
    if (why) {
      console.log(`skip ${t.name}: ${test.name} (${why})`)
      continue
    }
    const file = `${t.name}-${test.name}`.replace(/\W+/g, "-")
    try {
      await test.run(page, t)
      passed++
      console.log(`ok   ${t.name}: ${test.name}`)
    } catch (e) {
      failed++
      console.log(`FAIL ${t.name}: ${test.name}: ${e}`)
      await page.screenshot({ path: join(out, `${file}.png`) }).catch(() => {})
    }
  }
  if (errors.length) {
    failed++
    console.log(`FAIL ${t.name}: errors on the page:\n${errors.join("\n")}`)
  }
  if (shots) {
    await page.evaluate(() => {
      const f = (window as any).__fields
      f.plain.setValue("")
      f.rich.setValue(
        "# Notes\n\nSome **bold**, *italic* and `code`, with [a link](https://example.com).\n\n- one\n- two\n\n> quoted",
      )
    })
    await page.screenshot({ path: join(out, `${t.name.replace(/\W+/g, "-")}.png`), fullPage: true })
    await reset(page, "mentions", "Ask")
    await page.keyboard.type(" @a")
    await page.getByRole("option", { name: /Ada/ }).waitFor()
    await page.waitForTimeout(100)
    await page.screenshot({ path: join(out, `${t.name.replace(/\W+/g, "-")}-mention.png`) })
    await page.keyboard.press("Escape")
    await reset(
      page,
      "blocks",
      "> [!WARNING]\n> Mind the gap\n\n- [x] milk\n- [ ] eggs\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\nNext",
    )
    await page.locator("#blocks").screenshot({ path: join(out, `${t.name.replace(/\W+/g, "-")}-blocks-doc.png`) })
    await page.keyboard.type(" /")
    await page.getByRole("option", { name: "Table" }).waitFor()
    await page.waitForTimeout(100)
    await page.screenshot({ path: join(out, `${t.name.replace(/\W+/g, "-")}-blocks.png`) })
    await page.keyboard.press("Escape")
    await reset(page, "shared0", "Notes we both edit")
    await page.locator(`${editor("shared1")} .rk-collab-caret`).waitFor()
    await page.locator("#shared1").screenshot({ path: join(out, `${t.name.replace(/\W+/g, "-")}-collab.png`) })
  }
  await browser.close()
}
server.stop(true)
console.log(`\n${passed} passed, ${failed} failed, in ${((Date.now() - t0) / 1000).toFixed(1)} s`)
process.exit(failed ? 1 : 0)
