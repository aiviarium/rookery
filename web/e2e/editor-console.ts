// The rich-text editor where people use it: a project's About in the Rookery console, inside Sparrow's shell, against
// rookery/cmd/webdev on Postgres. Real key events in Chromium and WebKit, at desktop size and as a phone: deleting
// at a word, a line, across blocks, a range and everything; undo, redo and paste; tables (Tab, rows, getting below
// one, deleting one); the shell's own keys (Mod-B must not swap the renderer under the editor); and the field's kit
// menu on a right-click or a long press, with its formatting, "Turn into" and table entries.
//
// bun e2e/editor-console.ts [--shots] [--only=chromium|webkit]   (from web/; make web-editor-console-e2e)
// ROOKERY_TEST_POSTGRES is the database webdev keeps projects in (make pg-up). WEBDEV=path runs a built webdev.
// WEBKIT_LIBS as for e2e/editor.ts.

import { spawn } from "node:child_process"
import { chmodSync, mkdirSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { type BrowserContextOptions, type BrowserType, chromium, type Locator, type Page, webkit } from "playwright-core"
import { sparrowDir, webDir } from "../tools/solid"

const repo = resolve(webDir, "..")
const out = join(webDir, "e2e", "out")
mkdirSync(out, { recursive: true })
const shots = process.argv.includes("--shots")
const only = process.argv.find((a) => a.startsWith("--only="))?.slice(7)
const pg = process.env.ROOKERY_TEST_POSTGRES
if (!pg) {
  console.error("ROOKERY_TEST_POSTGRES is not set: projects need Postgres (make pg-up)")
  process.exit(2)
}
const log = (s: string) => console.log(s)
const since = (t: number) => `${((Date.now() - t) / 1000).toFixed(1)} s`

async function build(): Promise<string> {
  if (process.env.WEBDEV) return process.env.WEBDEV
  const bin = join(out, "webdev")
  const t = Date.now()
  const p = Bun.spawn(["go", "build", "-o", bin, "./rookery/cmd/webdev"], { cwd: repo, stderr: "inherit", stdout: "inherit" })
  if ((await p.exited) !== 0) throw new Error("go build ./rookery/cmd/webdev failed")
  log(`built webdev in ${since(t)}`)
  return bin
}

async function start(bin: string) {
  const child = spawn(bin, ["-postgres", pg!], {
    env: { ...process.env, SPARROW_DIR: sparrowDir() },
    stdio: ["ignore", "pipe", "pipe"],
  })
  let err = ""
  child.stderr.on("data", (b) => {
    err += String(b)
  })
  const info = await new Promise<{ url: string }>((ok, fail) => {
    let buf = ""
    const timer = setTimeout(() => fail(new Error(`webdev did not start within 60 s:\n${err}`)), 60_000)
    child.stdout.on("data", (b) => {
      buf += String(b)
      const nl = buf.indexOf("\n")
      if (nl >= 0) {
        clearTimeout(timer)
        ok(JSON.parse(buf.slice(0, nl)))
      }
    })
    child.on("exit", (c) => fail(new Error(`webdev exited (${c}):\n${err}`)))
  })
  const stop = () =>
    new Promise<void>((ok) => {
      if (child.exitCode !== null) return ok()
      const timer = setTimeout(() => {
        child.kill("SIGKILL")
        ok()
      }, 10_000)
      child.on("exit", () => {
        clearTimeout(timer)
        ok()
      })
      child.kill("SIGTERM")
    })
  return { info, stop }
}

/** Playwright's WebKit with extra libraries on its path, as e2e/editor.ts starts it. */
function webkitWithLibs(): string | undefined {
  const libs = process.env.WEBKIT_LIBS
  if (!libs) return undefined
  process.env.PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS = "1"
  const wpe = join(dirname(webkit.executablePath()), "minibrowser-wpe")
  const file = join(out, "webkit-console-run.sh")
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

type Target = { name: string; type: BrowserType; ctx: BrowserContextOptions; phone: boolean }
const desktop: BrowserContextOptions = { viewport: { width: 1400, height: 900 } }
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

const mod = process.platform === "darwin" ? "Meta" : "Control"
const failures: string[] = []

async function run(t: Target, url: string, webkitPath: string | undefined) {
  const browser = await t.type.launch({ headless: true, executablePath: t.type === webkit ? webkitPath : undefined })
  const ctx = await browser.newContext(t.ctx)
  // The console renderer, the one a desktop opens on; a phone opens the immersive one whatever this says.
  await ctx.addInitScript(() => localStorage.setItem("sparrow.ui.mode", "console"))
  if (t.type === chromium) await ctx.grantPermissions(["clipboard-read", "clipboard-write"])
  const page = await ctx.newPage()
  // Chooser interception on before any key could open one (see editor.ts).
  page.on("filechooser", () => {})
  const errors: string[] = []
  page.on("pageerror", (e) => errors.push(e.message))
  page.setDefaultTimeout(15_000)
  const tag = t.name.replace(/\W+/g, "-")

  const check = async (name: string, f: () => Promise<void>) => {
    const t0 = Date.now()
    try {
      await f()
      log(`ok   ${t.name}: ${name} (${since(t0)})`)
    } catch (e) {
      const file = join(out, `console-editor-${tag}-${name.replace(/\W+/g, "-")}.png`)
      await page.screenshot({ path: file }).catch(() => {})
      failures.push(`${t.name}: ${name}: ${String(e).split("\n")[0]}`)
      log(`FAIL ${t.name}: ${name}: ${e}\n     screenshot: ${file}`)
    }
  }

  try {
    await page.goto(url)
    await page.waitForFunction(
      () => (window as any).__sparrowHull?.loadedModules().some((m: { id: string }) => m.id === "rookery.console.web"),
      null,
      {
        timeout: 40_000,
      },
    )
    // Projects from the console's sidebar, or from the immersive home's apps on a phone.
    const side = page.locator(".sp-side__open", { has: page.locator(".sp-side__label", { hasText: /^Projects$/ }) }).first()
    await side
      .or(page.getByText("Projects", { exact: true }).first())
      .first()
      .waitFor()
    if (await side.isVisible()) await side.click()
    else await page.getByText("Projects", { exact: true }).first().click()
    const name = `About ${tag} ${Date.now() % 100000}`
    await page.getByRole("button", { name: "New project" }).first().click()
    await page.getByRole("textbox", { name: "Name", exact: true }).fill(name)
    await page.getByRole("button", { name: "Make it" }).click()
    // The new project opens on its page, or shows up in the list to open.
    const field = page.locator("[data-richtext]").first()
    await field.or(page.getByRole("cell", { name }).first()).first().waitFor()
    if (!(await field.isVisible())) await page.getByRole("cell", { name }).first().click()
    const pm = page.locator("[data-richtext='ready'] .ProseMirror").first()
    await pm.waitFor({ timeout: 20_000 })
    await runCases(page, pm, t, check, tag)
  } catch (e) {
    failures.push(`${t.name}: setup: ${String(e).split("\n")[0]}`)
    log(`FAIL ${t.name}: setup: ${e}`)
    await page.screenshot({ path: join(out, `console-editor-${tag}-setup.png`) }).catch(() => {})
  } finally {
    if (errors.length) failures.push(`${t.name}: page errors: ${errors.slice(0, 5).join("; ")}`)
    await browser.close()
  }
}

async function runCases(
  page: Page,
  pm: Locator,
  t: Target,
  check: (name: string, f: () => Promise<void>) => Promise<void>,
  tag: string,
) {
  const text = () => pm.evaluate((e: HTMLElement) => e.innerText.replace(/\s*\n\s*/g, "⏎").replace(/^⏎+|⏎+$/g, ""))
  const tp = (s: string) => page.keyboard.type(s, { delay: 10 })
  const key = async (k: string, n = 1) => {
    for (let i = 0; i < n; i++) await page.keyboard.press(k)
  }
  const clear = async () => {
    await pm.click()
    await key(`${mod}+a`)
    await key("Backspace")
  }
  /** Waits for the field's text to be `want`, for up to two seconds. */
  const expectText = async (want: string | RegExp) => {
    const ok = (got: string) => (typeof want === "string" ? got === want : want.test(got))
    const until = Date.now() + 2000
    let got = await text()
    while (!ok(got) && Date.now() < until) {
      await page.evaluate(() => new Promise(requestAnimationFrame))
      got = await text()
    }
    if (!ok(got)) throw new Error(`text is ${JSON.stringify(got)}, want ${want}`)
  }
  const slash = async (q: string) => {
    await tp(`/${q}`)
    await page.locator(".rk-suggest:not([hidden])").waitFor()
    await key("Enter")
    await page.locator(".rk-suggest:not([hidden])").waitFor({ state: "hidden" })
  }
  const tops = () => pm.evaluate((e: HTMLElement) => [...e.children].map((c) => c.tagName.toLowerCase()).join(" "))
  const menu = page.getByRole("menu")
  const pick = (label: string | RegExp) => menu.getByRole("menuitem", { name: label }).first().click()
  /** A right-click on `target`, near its start, or past the end of its text with `end`. */
  const openMenuAt = async (target: Locator, end = false) => {
    const box = (await target.boundingBox())!
    const x = end ? box.x + box.width - 8 : box.x + Math.min(20, box.width / 2)
    await page.mouse.click(x, box.y + box.height / 2, { button: "right" })
    await menu.waitFor()
  }

  await check("typing and Backspace at the end of a word", async () => {
    await clear()
    await tp("hello world")
    await key("Backspace", 3)
    await expectText("hello wo")
  })
  await check("Delete inside a word", async () => {
    await key("ArrowLeft", 3)
    await key("Delete")
    await expectText("hellowo")
  })
  await check("Backspace at a line's start joins it to the line before", async () => {
    await clear()
    await tp("one")
    await key("Enter")
    await tp("two")
    await key("Home")
    await key("Backspace")
    await expectText("onetwo")
  })
  await check("Delete at a line's end joins the next line", async () => {
    await clear()
    await tp("one")
    await key("Enter")
    await tp("two")
    await key("ArrowUp")
    await key("End")
    await key("Delete")
    await expectText("onetwo")
  })
  await check("a selected range deletes", async () => {
    await clear()
    await tp("abcdef")
    await key("Shift+ArrowLeft", 3)
    await key("Backspace")
    await expectText("abc")
  })
  await check("a selection across blocks deletes", async () => {
    await clear()
    await tp("first")
    await key("Enter")
    await tp("second")
    await key("Shift+ArrowUp")
    await key("Shift+Home")
    await key("Delete")
    await expectText("")
  })
  await check("select all, then Backspace", async () => {
    await clear()
    await tp("abc")
    await key("Enter")
    await tp("def")
    await key(`${mod}+a`)
    await key("Backspace")
    await expectText("")
  })
  await check("Backspace in the empty line after a heading", async () => {
    await clear()
    await tp("# Title")
    await key("Enter")
    await key("Backspace")
    await tp("X")
    await expectText("TitleX")
  })
  await check("Backspace in an empty list item", async () => {
    await clear()
    await tp("- item")
    await key("Enter")
    await key("Backspace")
    await tp("Z")
    await expectText(/^item⏎Z$/)
  })
  await check("undo and redo", async () => {
    await clear()
    await tp("undo me")
    await page.waitForTimeout(600)
    await tp(" more")
    await key(`${mod}+z`)
    await expectText("undo me")
    await key(`${mod}+Shift+z`)
    await expectText("undo me more")
  })
  await check("paste", async () => {
    await clear()
    await pm.evaluate((e: HTMLElement) => {
      const dt = new DataTransfer()
      dt.setData("text/plain", "pasted text")
      e.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }))
    })
    await expectText("pasted text")
  })
  await check("Mod-B makes bold and leaves the shell where it is", async () => {
    await clear()
    await tp("make bold")
    await key("Shift+Home")
    const before = await pm.elementHandle()
    await key(`${mod}+b`)
    await pm.locator("strong").waitFor()
    // The same editor, still mounted: the shell didn't swap renderers under it.
    const same = await before!.evaluate((e) => e.isConnected)
    if (!same) throw new Error("the editor was remounted")
  })
  await check("Backspace in an empty code block", async () => {
    await clear()
    await slash("code")
    await key("Backspace")
    await key("Backspace")
    await tp("t")
    await expectText("t")
  })
  await check("a mention, then Backspace removes it", async () => {
    await clear()
    await tp("hi @ad")
    // People come from the server: until the search for "ad" is back, the list still shows the rows for "a",
    // and Enter is left to the field.
    await page.locator(".rk-suggest:not([hidden]):not([aria-busy]) [role=option]").first().waitFor()
    await key("Enter")
    await pm.locator(".rk-mention").waitFor()
    await key("Backspace", 2)
    await expectText(/^hi ?$/)
  })
  await check("Mod-Shift-Up moves a block", async () => {
    await clear()
    await tp("one")
    await key("Enter")
    await tp("two")
    await key(`${mod}+Shift+ArrowUp`)
    await expectText("two⏎one")
  })

  // Tables.
  const rows = () => pm.locator("tr").count()
  await check("a table: Tab moves between cells, and past the last one adds a row", async () => {
    await clear()
    await slash("table")
    await tp("A1")
    await key("Tab")
    await tp("B1")
    // Shift-Tab goes back a cell and selects what is in it, as Tab does.
    await key("Shift+Tab")
    await key("End")
    await tp("!")
    await expectText(/^A1!⏎B1/)
    if ((await rows()) !== 3) throw new Error(`rows ${await rows()}`)
    await key("Tab", 9)
    await tp("Z")
    if ((await rows()) !== 4) throw new Error(`rows after Tab past the end: ${await rows()}`)
  })
  if (shots) await page.screenshot({ path: join(out, `console-editor-${tag}-table.png`) })
  await check("a table at the end has a line below it", async () => {
    await clear()
    await slash("table")
    await key(`${mod}+End`)
    await tp("below")
    await expectText(/below$/)
    if ((await tops()) !== "div p") throw new Error(`blocks: ${await tops()}`)
  })
  await check("Backspace from the line below a table deletes the table", async () => {
    await key("Home")
    await key("Backspace", 3)
    if ((await tops()) !== "p") throw new Error(`blocks: ${await tops()}`)
    await expectText("below")
  })
  await check("select all deletes a table", async () => {
    await clear()
    await slash("table")
    await tp("x")
    await key(`${mod}+a`)
    await key("Backspace")
    await expectText("")
    await tp("ok")
    await expectText("ok")
  })

  // The field's menu.
  await check("a right-click opens the kit's menu", async () => {
    await clear()
    await tp("menu here")
    await openMenuAt(pm.locator("p").first())
    for (const item of ["Cut", "Copy", "Paste", "Select all", "Turn into…"])
      await menu.getByRole("menuitem", { name: item, exact: true }).waitFor()
    await key("Escape")
    await menu.waitFor({ state: "hidden" })
  })
  await check("the menu formats a selection", async () => {
    await clear()
    await tp("make it bold")
    await key("Shift+Home")
    await openMenuAt(pm.locator("p").first())
    await pick("Format…")
    await pick("Bold")
    await pm.locator("strong").waitFor()
    await expectText("make it bold")
  })
  if (shots) {
    await key("Shift+Home")
    await page.screenshot({ path: join(out, `console-editor-${tag}-selection.png`) })
  }
  await check("the menu turns a block into a heading", async () => {
    await clear()
    await tp("a title")
    await openMenuAt(pm.locator("p").first())
    await pick("Turn into…")
    await pick("Heading 1")
    await pm.locator("h1").waitFor()
  })
  await check("the menu turns a list item into a quote", async () => {
    await clear()
    await tp("- listed")
    await openMenuAt(pm.locator("li").first())
    await pick("Turn into…")
    await pick("Quote")
    await pm.locator("blockquote").waitFor()
    if (await pm.locator("li").count()) throw new Error("still a list")
  })
  await check("the menu in a table adds and deletes rows and columns", async () => {
    await clear()
    await slash("table")
    await openMenuAt(pm.locator("td").first())
    if (shots) await page.screenshot({ path: join(out, `console-editor-${tag}-menu.png`) })
    await pick("Table…")
    await menu.getByRole("menuitem", { name: "Insert row below" }).waitFor()
    if (shots) await page.screenshot({ path: join(out, `console-editor-${tag}-menu-table.png`) })
    await pick("Insert row below")
    // An entry runs once its menu has closed.
    await pm.locator("tr").nth(3).waitFor()
    await openMenuAt(pm.locator("td").first())
    await pick("Table…")
    await pick("Insert column right")
    await pm.locator("tr").first().locator("th, td").nth(3).waitFor()
    await openMenuAt(pm.locator("td").first())
    await pick("Table…")
    await pick("Delete table")
    await pm.locator("table").waitFor({ state: "detached" })
  })
  if (t.type === chromium && !t.phone)
    await check("the menu copies and pastes", async () => {
      await clear()
      await tp("copied")
      await key(`${mod}+a`)
      await openMenuAt(pm.locator("p").first())
      await pick("Copy")
      await page.waitForTimeout(100)
      await key("End")
      await openMenuAt(pm.locator("p").first(), true)
      await pick("Paste")
      await expectText(/^copied ?copied$/)
    })
  if (t.phone)
    await check("a long press opens the kit's menu", async () => {
      await clear()
      await tp("press me")
      const box = (await pm.locator("p").first().boundingBox())!
      const at = { x: box.x + 20, y: box.y + box.height / 2 }
      // A finger resting on the text: pointer events as a touch screen sends them, then nothing for 600 ms.
      await pm.evaluate((e: HTMLElement, at) => {
        e.dispatchEvent(
          new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch", clientX: at.x, clientY: at.y, isPrimary: true }),
        )
      }, at)
      await page.waitForTimeout(700)
      await menu.waitFor()
      await pm.evaluate((e: HTMLElement) =>
        e.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, pointerType: "touch" })),
      )
      await key("Escape")
    })
}

const t0 = Date.now()
const bin = await build()
const { info, stop } = await start(bin)
const webkitPath = webkitWithLibs()
try {
  for (const t of targets) await run(t, info.url, webkitPath)
} finally {
  await stop()
}
log(`${failures.length ? "FAIL" : "ok"}: the editor in the console, ${targets.length} browsers, ${since(t0)}`)
for (const f of failures) log(`  ${f}`)
process.exit(failures.length ? 1 : 0)
