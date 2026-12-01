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

const bundle = Bun.file(process.env.CODE_JS ?? join(webDir, "..", "rookery", "console", "bundle", "code.js"))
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
    window.__module = module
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

// A language server that is only a script: it answers initialize, hover and completion, and flags every "BAD" in
// the text it is shown. It talks as a server behind a WebSocket does, one JSON-RPC message in each frame.
const documents = new Map<string, string>()
function flagged(uri: string) {
  const diagnostics: unknown[] = []
  for (const [line, text] of (documents.get(uri) ?? "").split("\n").entries()) {
    for (const m of text.matchAll(/BAD/g)) {
      diagnostics.push({
        range: { start: { line, character: m.index }, end: { line, character: m.index + 3 } },
        severity: 1,
        message: "no BAD here",
        source: "fake",
      })
    }
  }
  return diagnostics
}
const sockets = new Set<{ close(): void }>()
const stats = { initialize: 0, didOpen: 0 }
const serverSocket = {
  open(ws: { close(): void }) {
    sockets.add(ws)
  },
  close(ws: { close(): void }) {
    sockets.delete(ws)
  },
  message(ws: { send(s: string): void }, raw: string | Buffer) {
    const msg = JSON.parse(String(raw)) as { id?: number; method?: string; params?: any }
    const reply = (result: unknown) => ws.send(JSON.stringify({ jsonrpc: "2.0", id: msg.id, result }))
    const notify = (method: string, params: unknown) => ws.send(JSON.stringify({ jsonrpc: "2.0", method, params }))
    switch (msg.method) {
      case "initialize":
        stats.initialize++
        return reply({
          capabilities: { textDocumentSync: 1, hoverProvider: true, completionProvider: { triggerCharacters: ["."] } },
          serverInfo: { name: "fake" },
        })
      case "textDocument/didOpen": {
        stats.didOpen++
        const d = msg.params.textDocument
        documents.set(d.uri, d.text)
        return notify("textDocument/publishDiagnostics", { uri: d.uri, diagnostics: flagged(d.uri) })
      }
      case "textDocument/didChange": {
        const uri = msg.params.textDocument.uri
        documents.set(uri, msg.params.contentChanges.at(-1).text)
        return notify("textDocument/publishDiagnostics", { uri, diagnostics: flagged(uri) })
      }
      case "textDocument/hover":
        return reply({ contents: { kind: "markdown", value: "**answer** from the fake server" } })
      case "textDocument/completion":
        return reply({ isIncomplete: false, items: [{ label: "fakeCompletion", kind: 3, insertText: "fakeCompletion" }] })
      case "shutdown":
        return reply(null)
      default:
        if (msg.id !== undefined) reply(null)
    }
  },
}
const server = Bun.serve({
  port: 0,
  hostname: "127.0.0.1",
  fetch(req, srv) {
    const path = new URL(req.url).pathname
    if (path === "/drop") {
      for (const ws of sockets) ws.close()
      return new Response(JSON.stringify(stats))
    }
    if (path === "/stats") return new Response(JSON.stringify(stats))
    if (path === "/lsp") return srv.upgrade(req) ? undefined : new Response("upgrade", { status: 400 })
    if (path === "/code.js") return new Response(bundle, { headers: { "content-type": "text/javascript" } })
    return new Response(page, { headers: { "content-type": "text/html" } })
  },
  websocket: serverSocket,
})

const browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM || undefined })
const p = await browser.newPage({ viewport: { width: 1000, height: 600 } })
const errors: string[] = []
if (process.env.STACK) p.on("console", (m) => console.log("page:", m.text().slice(0, 300)))
p.on("pageerror", (e) => errors.push(process.env.STACK ? String(e.stack).slice(0, 700) : e.message))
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
      // The lines are tokenized one after another: wait for the comment and the string too.
      await p.waitForFunction(
        () => {
          const texts = [...document.querySelectorAll(".view-line span span")].map((s) =>
            (s.textContent ?? "").replace(/\u00a0/g, " "),
          )
          return texts.some((t) => t.startsWith("// a")) && texts.some((t) => t.includes('"text"'))
        },
        null,
        { timeout: 15000 },
      )
      await p.waitForFunction(
        (want) =>
          [...document.querySelectorAll<HTMLElement>(".view-line span span")].some(
            (s) => (s.textContent ?? "").replace(/\u00a0/g, " ").startsWith("// a") && getComputedStyle(s).color === want,
          ),
        await css(p, "var(--sp-syn-c)"),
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
    name: "a language server over a WebSocket gives diagnostics, hover and completion",
    async run(p) {
      await p.evaluate(async (port) => {
        const m = (window as any).__module
        ;(window as any).__server = await m.attachLanguageServer({
          name: "fake",
          languages: ["typescript"],
          open: () => m.webSocketChannel(`ws://127.0.0.1:${port}/lsp`),
        })
      }, server.port)
      await p.locator(".monaco-editor .view-lines").click()
      await p.keyboard.press("Control+End")
      await p.keyboard.type("\nconst BAD = 1")
      await p.locator(".monaco-editor .squiggly-error").first().waitFor()
      // Hover over the answer token on line two.
      await p.evaluate(() => (window as any).__editor.run("editor.action.showHover"))
      await p.locator(".monaco-hover").first().waitFor()
      await p.keyboard.press("Escape")
      await p.mouse.move(150, 70)
      await p.locator(".monaco-hover:visible", { hasText: "answer from the fake server" }).first().waitFor()
      await p.keyboard.press("End")
      await p.keyboard.press("Enter")
      await p.keyboard.press("Control+Space")
      await p.locator(".suggest-widget:visible", { hasText: "fakeCompletion" }).waitFor()
      await p.keyboard.press("Escape")
      await p.evaluate(() => (window as any).__server.dispose())
    },
  },
  {
    name: "a view of code is read-only and sized to its text",
    async run(p) {
      const text = Array.from({ length: 6 }, (_, i) => `const line${i} = ${i}`).join("\n")
      const info = await p.evaluate(async (text) => {
        const el = document.createElement("div")
        el.id = "view"
        el.style.cssText = "margin:16px;border:1px solid var(--sp-line)"
        document.body.append(el)
        const e = await (window as any).__module.createEditor(el, {
          value: text,
          path: "/view.ts",
          label: "View",
          view: true,
          maxHeight: 400,
        })
        ;(window as any).__view = e
        await new Promise((r) => setTimeout(r, 300))
        return { height: el.getBoundingClientRect().height }
      }, text)
      // Six lines at the editor's line height, with its padding: a few hundred pixels at most, more than one line.
      expect(info.height > 80 && info.height < 300, `the view is ${info.height}px tall`)
      await p.locator("#view .view-lines").click()
      await p.keyboard.type("typed")
      expect((await p.evaluate(() => (window as any).__view.value())) === text, "a view was edited")
      // Focus goes elsewhere first, as it does when a person closes the panel; then, as an unmount does, the
      // element goes and the editor is disposed.
      await p.mouse.click(900, 580)
      await p.evaluate(() => {
        document.getElementById("view")!.remove()
        ;(window as any).__view.destroy()
      })
    },
  },
  {
    name: "a diff shows the changes, side by side and inline, in the tokens' colours",
    async run(p) {
      const before = ["export const a = 1", "export const b = 2", "export const c = 3"].join("\n")
      const after = ["export const a = 1", "export const b = 20", "export const c = 3", "export const d = 4"].join("\n")
      await p.evaluate(
        async ([before, after]) => {
          const el = document.createElement("div")
          el.id = "diff"
          el.style.cssText = "height:240px;margin:16px;border:1px solid var(--sp-line)"
          document.body.append(el)
          ;(window as any).__diff = await (window as any).__module.createDiffEditor(el, {
            original: before,
            modified: after,
            path: "/d.ts",
            label: "Diff",
          })
        },
        [before, after],
      )
      await p.locator("#diff .monaco-diff-editor").waitFor()
      await p.waitForFunction(() => (window as any).__diff.changes() === 2, null, { timeout: 15000 })
      expect(
        (await p.locator("#diff .editor.original").count()) === 1 && (await p.locator("#diff .editor.modified").count()) === 1,
        "not two sides",
      )
      // The inserted lines take the colour of --sp-ok at 10%, from the tokens.
      await p.locator("#diff .line-insert").first().waitFor({ timeout: 15000 })
      const bg = await p.evaluate(() => {
        const el = document.querySelector<HTMLElement>("#diff .line-insert")
        return el ? getComputedStyle(el).backgroundColor : ""
      })
      expect(bg !== "" && bg !== "rgba(0, 0, 0, 0)", `an inserted line has no colour: ${bg}`)
      if (shots) await p.screenshot({ path: join(out, "code-diff.png") })
      await p.evaluate(() => (window as any).__diff.setSideBySide(false))
      await p.waitForFunction(
        () =>
          document.querySelectorAll("#diff .editor.original").length === 0 ||
          !!document.querySelector("#diff .monaco-diff-editor.side-by-side") === false,
      )
      await p.evaluate(() => (window as any).__diff.setSides("x", "x\ny"))
      await p.waitForFunction(() => (window as any).__diff.changes() === 1, null, { timeout: 15000 })
      expect((await p.evaluate(() => (window as any).__diff.value())) === "x\ny", "the modified side is not the new text")
      await p.evaluate(() => {
        document.getElementById("diff")!.remove()
        ;(window as any).__diff.destroy()
      })
    },
  },
  {
    name: "a dropped connection to the language server is opened again, with the documents sent again",
    async run(p) {
      const before = { ...stats }
      await p.evaluate(async (port) => {
        const m = (window as any).__module
        ;(window as any).__states = []
        ;(window as any).__server = await m.attachLanguageServer({
          name: "fake",
          languages: ["typescript"],
          open: () => m.webSocketChannel(`ws://127.0.0.1:${port}/lsp`),
          reconnect: { delayMs: 50 },
          onState: (s: string) => (window as any).__states.push(s),
        })
      }, server.port)
      await p.waitForFunction(() => (window as any).__states.includes("ready"))
      expect(
        stats.initialize === before.initialize + 1 && stats.didOpen > before.didOpen,
        "the server was not started with the open file",
      )
      const opened = stats.didOpen
      for (const ws of sockets) ws.close()
      await p.waitForFunction(() => (window as any).__states.join() === "ready,reconnecting,ready", null, { timeout: 15000 })
      expect(stats.initialize === before.initialize + 2, `initialize ran ${stats.initialize - before.initialize} times`)
      expect(stats.didOpen > opened, "the open file was not sent again")
      await p.evaluate(() => (window as any).__server.dispose())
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
for (const c of cases.filter((c) => !process.env.ONLY || c.name.includes(process.env.ONLY) || c === cases[0])) {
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
