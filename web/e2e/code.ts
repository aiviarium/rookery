// The code editor in headless Chromium, from the module as it ships (rookery/console/bundle/code.js: run
// make web-bundle first): open a file, type, highlighting, the theme from Sparrow's tokens in dark and light, and
// the keys the shell owns, which Monaco must leave to the window's bubble-phase listener (spec/ui.md 5.14).
//
// bun e2e/code.ts [--shots]   (from web/; make web-code-e2e). PLAYWRIGHT_CHROMIUM names Chromium.

import { mkdirSync } from "node:fs"
import { join } from "node:path"
import { chromium, type Page } from "playwright-core"
import { webDir } from "../tools/solid"

const out = join(webDir, "e2e", "out")
mkdirSync(out, { recursive: true })
const shots = process.argv.includes("--shots")

const bundle = Bun.file(join(webDir, "..", "rookery", "console", "bundle", "code.js"))
const tokens = await Bun.file(join(webDir, "e2e", "tokens.css")).text()

const source = [
  "import { join } from 'node:path'",
  "export const answer: number = 42",
  "// a comment",
  'const s = "text"',
  "function f(x) { return x + 1 }",
].join("\n")

// The page stands in for the shell: it registers the module as the client's host would, and listens on the window
// in the bubble phase for the keys the shell owns, counting what reaches it.
const page = `<!doctype html><html><head><meta charset="utf-8">
<style>
${tokens}
body { margin:0; background:var(--sp-bg); color:var(--sp-text); font-family:var(--sp-font); font-size:var(--sp-fs-body); }
#mount { height: 360px; margin: 16px; border: 1px solid var(--sp-line); }
</style></head><body class="sp-ui"><div id="mount"></div>
<script type="module">
  const log = (window.__shell = [])
  window.addEventListener("keydown", (e) => {
    if (e.defaultPrevented) return
    const mod = e.ctrlKey || e.metaKey
    if (mod && e.shiftKey && e.key.toLowerCase() === "p") log.push("palette")
    else if (mod && !e.shiftKey && e.key.toLowerCase() === "k") log.push("k")
    else if (mod && !e.shiftKey && e.key.toLowerCase() === "s") log.push("save-leaked")
  })
  // What a context-menu trigger around the editor sees: the event, reaching it unclaimed.
  window.__menu = []
  document.getElementById("mount").parentElement.addEventListener("contextmenu", (e) => window.__menu.push(e.defaultPrevented ? "claimed" : "open"))
  window.__saved = []
  window.__changes = []
  try {
    let module
    const { default: register } = await import("/code.js")
    register({ module: { facet: "e2e" }, provide: (_key, m) => (module = m) })
    window.__editor = await module.createEditor(document.getElementById("mount"), {
      value: ${JSON.stringify(source)},
      path: "/src/answer.ts",
      label: "Code",
      onChange: (v) => window.__changes.push(v),
      onSave: (v) => window.__saved.push(v),
    })
    window.__ready = true
  } catch (e) {
    window.__failed = String(e && e.stack || e)
  }
</script></body></html>`

const server = Bun.serve({
  port: 0,
  hostname: "127.0.0.1",
  fetch(req) {
    if (new URL(req.url).pathname === "/code.js") return new Response(bundle, { headers: { "content-type": "text/javascript" } })
    return new Response(page, { headers: { "content-type": "text/html" } })
  },
})

const browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM || undefined })
const p = await browser.newPage({ viewport: { width: 1000, height: 600 } })
const errors: string[] = []
p.on("pageerror", (e) => errors.push(e.message))
p.setDefaultTimeout(30000)

type Case = { name: string; run: (p: Page) => Promise<void> }
const expect = (cond: unknown, what: string) => {
  if (!cond) throw new Error(what)
}
const shell = (p: Page) => p.evaluate(() => (window as any).__shell as string[])
const css = (p: Page, expr: string) =>
  p.evaluate((expr) => {
    const el = document.createElement("span")
    el.style.color = expr
    document.getElementById("mount")!.append(el)
    const c = getComputedStyle(el).color
    el.remove()
    return c
  }, expr)
/** The colour of the token span whose text is `text`. */
const tokenColor = (p: Page, text: string) =>
  p.evaluate((text) => {
    const spans = [...document.querySelectorAll<HTMLElement>(".view-line span span")]
    const s = spans.find((x) => (x.textContent ?? "").replace(/\u00a0/g, " ").startsWith(text))
    return s ? getComputedStyle(s).color : null
  }, text)
const background = (p: Page) =>
  p.evaluate(() =>
    getComputedStyle(document.querySelector(".monaco-editor")!).getPropertyValue("--vscode-editor-background").trim(),
  )

const cases: Case[] = [
  {
    name: "opens the file with its text",
    async run(p) {
      await p.waitForFunction(() => (window as any).__ready || (window as any).__failed)
      const failed = await p.evaluate(() => (window as any).__failed)
      expect(!failed, `the editor didn't start: ${failed}`)
      await p.locator(".monaco-editor .view-lines").waitFor()
      expect(
        (await p.locator(".view-lines").innerText()).replace(/\u00a0/g, " ").includes("export const answer"),
        "the text is not shown",
      )
      expect((await p.evaluate(() => (window as any).__editor.value())) === source, "value() differs")
    },
  },
  {
    name: "highlights from the grammar, in the syntax tokens",
    async run(p) {
      // The grammar loads after the text shows: wait for a keyword to get its own colour.
      await p.waitForFunction(
        () =>
          [...document.querySelectorAll(".view-line span span")].some(
            (s) =>
              (s.textContent ?? "").startsWith("export") &&
              getComputedStyle(s).color !== getComputedStyle(document.querySelector(".view-lines")!).color,
          ),
        null,
        { timeout: 15000 },
      )
      expect(
        (await tokenColor(p, "export")) === (await css(p, "var(--sp-syn-k)")),
        `keyword colour ${await tokenColor(p, "export")} is not --sp-syn-k ${await css(p, "var(--sp-syn-k)")}`,
      )
      expect((await tokenColor(p, "// a comment")) === (await css(p, "var(--sp-syn-c)")), "comment colour")
      expect((await tokenColor(p, '"text"')) === (await css(p, "var(--sp-syn-s)")), "string colour")
    },
  },
  {
    name: "the editor takes the surface from the tokens",
    async run(p) {
      const want = await css(p, "var(--sp-surface)")
      const got = await p.evaluate(() => getComputedStyle(document.querySelector(".monaco-editor-background")!).backgroundColor)
      expect(got === want, `background ${got}, want ${want}`)
    },
  },
  {
    name: "typing changes the text and reports it",
    async run(p) {
      await p.locator(".monaco-editor .view-lines").click()
      await p.keyboard.press("Control+End")
      await p.keyboard.type("\nlet typed = 1")
      const v = await p.evaluate(() => (window as any).__editor.value() as string)
      expect(v.endsWith("let typed = 1"), `value is ${JSON.stringify(v.slice(-30))}`)
      const changes = await p.evaluate(() => (window as any).__changes as string[])
      expect(changes.at(-1) === v, "onChange didn't report the last text")
    },
  },
  {
    name: "light theme follows data-theme",
    async run(p) {
      await p.evaluate(() => document.documentElement.setAttribute("data-theme", "light"))
      const want = await css(p, "var(--sp-surface)")
      expect(want.includes("255, 255, 255"), `light surface ${want}`)
      await p.waitForFunction(
        (want) => getComputedStyle(document.querySelector(".monaco-editor-background")!).backgroundColor === want,
        want,
      )
      await p.waitForFunction(
        (want) =>
          [...document.querySelectorAll(".view-line span span")].some(
            (s) => (s.textContent ?? "").startsWith("export") && getComputedStyle(s).color === want,
          ),
        await css(p, "var(--sp-syn-k)"),
      )
      if (shots) await p.screenshot({ path: join(out, "code-light.png") })
      await p.evaluate(() => document.documentElement.setAttribute("data-theme", "dark"))
      await p.waitForFunction(
        (want) => getComputedStyle(document.querySelector(".monaco-editor-background")!).backgroundColor === want,
        await css(p, "var(--sp-surface)"),
      )
    },
  },
  {
    name: "Ctrl+Shift+P and Ctrl+K reach the shell, not Monaco's palette",
    async run(p) {
      await p.locator(".monaco-editor .view-lines").click()
      await p.keyboard.press("Control+Shift+P")
      await p.keyboard.press("F1")
      await p.keyboard.press("Control+K")
      const seen = await shell(p)
      expect(seen.join() === "palette,k", `the shell saw ${seen.join() || "nothing"}`)
      expect((await p.locator(".quick-input-widget:visible").count()) === 0, "Monaco's palette opened")
    },
  },
  {
    name: "Ctrl+S is claimed by the editor and saves",
    async run(p) {
      await p.locator(".monaco-editor .view-lines").click()
      await p.keyboard.press("Control+S")
      const saved = await p.evaluate(() => (window as any).__saved as string[])
      expect(
        saved.length === 1 && saved[0] === (await p.evaluate(() => (window as any).__editor.value())),
        "onSave wasn't called with the text",
      )
      expect(!(await shell(p)).includes("save-leaked"), "Ctrl+S reached the shell")
    },
  },
  {
    name: "the context menu has the editor's actions and Monaco's own stays shut",
    async run(p) {
      await p.locator(".monaco-editor .view-lines").click({ button: "right" })
      expect((await p.locator(".context-view:visible .actions-container").count()) === 0, "Monaco opened its own context menu")
      expect(
        (await p.evaluate(() => (window as any).__menu as string[])).join() === "open",
        "the context menu event didn't reach a trigger around the editor",
      )
      await p.keyboard.press("Control+A")
      const items = await p.evaluate(() => (window as any).__editor.menu().map((i: any) => i.label) as string[])
      expect(
        items.includes("Copy") && items.includes("Cut") && items.includes("Paste") && items.includes("Format document"),
        `menu: ${items.join()}`,
      )
    },
  },
]

let failed = 0
await p.goto(`http://127.0.0.1:${server.port}/`)
for (const c of cases) {
  try {
    await c.run(p)
    console.log(`ok   ${c.name}`)
  } catch (e) {
    failed++
    console.log(`FAIL ${c.name}: ${e}`)
    await p.screenshot({ path: join(out, `code-${c.name.replace(/\W+/g, "-")}.png`) }).catch(() => {})
  }
}
if (shots) await p.screenshot({ path: join(out, "code-dark.png") })
if (errors.length) {
  failed++
  console.log(`FAIL errors on the page:\n${errors.join("\n")}`)
}
await browser.close()
server.stop(true)
process.exit(failed ? 1 : 0)
