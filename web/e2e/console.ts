// The console end to end: Sparrow's desktop page in headless Chromium, against rookery/cmd/webdev (a hub,
// rookery serve on the in-memory platform with the mesh and a fake rookery.plugins, and a rookeryd as host
// web-1), signed in as the owner. It checks that the hull accepts the module under the web root and refuses it
// under another key, then manages hosts, a terminal, files, access, the mesh, plugins, jobs and audit from the
// page alone.
//
// bun e2e/console.ts [--keep]   (from web/; make web-e2e). WEBDEV=path runs a built webdev instead of building.

import { spawn } from "node:child_process"
import { mkdirSync } from "node:fs"
import { join, resolve } from "node:path"
import { type Browser, chromium, type Page } from "playwright-core"
import { sparrowDir, webDir } from "../tools/solid"

const repo = resolve(webDir, "..")
const out = join(webDir, "e2e", "out")
mkdirSync(out, { recursive: true })
const STEP_MS = 15_000

interface Info {
  url: string
  owner: string
  member: string
  rootKey: string
  host: string
  root: string
  plugins: string
}

const log = (s: string) => console.log(s)
const t0 = Date.now()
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

async function start(bin: string): Promise<{ info: Info; stop: () => Promise<void>; stderr: () => string }> {
  const child = spawn(bin, [], { env: { ...process.env, SPARROW_DIR: sparrowDir() }, stdio: ["ignore", "pipe", "pipe"] })
  let err = ""
  child.stderr.on("data", (b) => {
    err += String(b)
  })
  const info = await new Promise<Info>((ok, fail) => {
    let buf = ""
    const timer = setTimeout(() => fail(new Error(`webdev did not start within 30 s:\n${err}`)), 30_000)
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
  // webdev removes its state directory once everything in it has stopped: wait for that, up to 10 s.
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
  return { info, stop, stderr: () => err }
}

/** Waits until the page's text has all of these. */
async function sees(page: Page, scope: string, ...texts: string[]) {
  const end = Date.now() + STEP_MS
  for (;;) {
    const text = await page
      .locator(scope)
      .first()
      .innerText()
      .catch(() => "")
    const missing = texts.filter((t) => !text.includes(t))
    if (missing.length === 0) return
    if (Date.now() > end) throw new Error(`"${missing.join('", "')}" not shown in ${scope}; it shows:\n${text.slice(0, 1500)}`)
    await page.waitForTimeout(100)
  }
}

const results: { name: string; ms: number; ok: boolean; error?: string }[] = []

async function step(page: Page, name: string, f: () => Promise<void>) {
  const t = Date.now()
  try {
    await f()
    results.push({ name, ms: Date.now() - t, ok: true })
    if (process.argv.includes("--shots")) await page.screenshot({ path: join(out, `ok-${results.length}.png`) })
    log(`ok   ${name} (${since(t)})`)
  } catch (e) {
    const file = join(out, `${name.replace(/\W+/g, "-")}.png`)
    await page.screenshot({ path: file, fullPage: true }).catch(() => {})
    results.push({ name, ms: Date.now() - t, ok: false, error: String(e) })
    log(`FAIL ${name} (${since(t)}): ${e}\n     screenshot: ${file}`)
    throw e
  }
}

/** The console sidebar's row for a place, by its label. */
const sideRow = (page: Page, label: string) =>
  page.locator(".sp-side__open", { has: page.locator(".sp-side__label", { hasText: new RegExp(`^${label}$`) }) }).first()

/** A view in the sidebar: a place's root views, or the views of the thing entered, grouped under their lenses. */
const viewRow = (page: Page, label: string) =>
  page.locator(".sp-side__open", { has: page.locator(".sp-side__label", { hasText: new RegExp(`^${label}$`) }) }).last()

/** Opens an app, and one of its root's views when it has them. */
async function place(page: Page, label: string, view?: string) {
  // Inside a thing the sidebar lists its views: go back up until the app's row shows.
  for (let i = 0; i < 4 && !(await sideRow(page, label).isVisible()); i++) {
    const up = page.locator(".sp-side__up")
    if (!(await up.isVisible())) break
    await up.click()
  }
  await sideRow(page, label).click()
  if (view) await viewRow(page, view).click()
}

/** A view of the thing entered, from the sidebar, where it sits under its lens's heading. */
async function thingView(page: Page, lensLabel: string, view: string) {
  await page.locator(".sp-side").getByText(lensLabel, { exact: true }).first().waitFor()
  await viewRow(page, view).click()
}

const area = "main, body"

/** Picks an item from the menu of the table row with a cell of exactly this text. */
async function rowMenu(page: Page, row: string, item: string) {
  const cell = page.getByRole("cell", { name: row, exact: true })
  await page.locator("tr", { has: cell }).first().getByRole("button", { name: "Row actions" }).click()
  await page.getByRole("menuitem", { name: item }).click()
}

async function run(browser: Browser, info: Info) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  // The console, the dense renderer these steps drive; a wide screen opens on the immersive one by default.
  await ctx.addInitScript(() => localStorage.setItem("sparrow.ui.mode", "console"))
  const page = await ctx.newPage()
  const errors: string[] = []
  page.on("pageerror", (e) => errors.push(e.message))
  if (process.env.E2E_LOG) page.on("console", (m) => log(`page ${m.type()}: ${m.text().slice(0, 400)}`))
  page.setDefaultTimeout(STEP_MS)

  await step(page, "the module loads, signed by the web root", async () => {
    await page.goto(info.url)
    await sideRow(page, "Hosts").waitFor()
    const loaded = await page.evaluate(() => (window as any).__sparrowHull.loadedModules().map((m: { id: string }) => m.id))
    if (!loaded.includes("rookery.console.web")) throw new Error(`loaded: ${loaded}`)
    for (const p of ["Rookery", "Machines", "Projects", "Mesh", "Provisioners", "People", "Activity", "Plugins", "Settings"])
      await sideRow(page, p).waitFor()
  })

  await step(page, "the overview counts web-1 online", async () => {
    await place(page, "Rookery")
    await sees(page, area, "Online", "web-1")
  })

  await step(page, "hosts lists web-1 online", async () => {
    await place(page, "Hosts")
    await sees(page, area, "web-1", "online", "env=dev")
  })

  await step(page, "a terminal on web-1 runs a command", async () => {
    await page.getByRole("cell", { name: "web-1" }).first().click()
    await thingView(page, "Use", "Sessions")
    await page.getByRole("button", { name: "New terminal" }).click()
    const term = page.locator("[data-terminal]").first()
    await term.waitFor()
    // The shell's prompt, whatever it is: the screen has more than "Connecting…".
    await page.waitForFunction(() => {
      const t = document.querySelector("[data-terminal]")?.textContent ?? ""
      return t.trim().length > 0 && !t.includes("Connecting")
    })
    await term.click()
    await page.keyboard.type("echo rk6-$((6*7))")
    await page.keyboard.press("Enter")
    await sees(page, "[data-terminal]", "rk6-42")
  })

  await step(page, "web-1's head: one button, the rest in its menu, Remove last", async () => {
    await place(page, "Hosts")
    await page.getByRole("cell", { name: "web-1" }).first().click()
    await thingView(page, "Use", "Overview")
    // webdev's rookeryd has no build, so updating it is the one button.
    await page.getByRole("button", { name: "Update rookeryd" }).waitFor()
    await page.getByRole("button", { name: "web-1 actions" }).click()
    const items = await page.getByRole("menuitem").allTextContents()
    if (items.map((t) => t.trim()).join(",") !== "Rename,Labels,Remove") throw new Error(`the menu is ${items}`)
    await page.keyboard.press("Escape")
    await page.getByRole("menu").waitFor({ state: "hidden" })
  })

  await step(page, "files on web-1", async () => {
    await place(page, "Hosts")
    await page.getByRole("cell", { name: "web-1" }).first().click()
    await thingView(page, "Use", "Files")
    await sees(page, area, "README.txt")
    // A double-click opens a file as a segment of its own, the code editor (Monaco) filling the view; its text has
    // no-break spaces.
    await page.getByRole("cell", { name: "README.txt", exact: true }).dblclick()
    await page.locator(".rk-file .monaco-editor .view-lines").waitFor({ timeout: 60_000 })
    await page.waitForFunction(() =>
      document
        .querySelector(".rk-file .monaco-editor .view-lines")
        ?.textContent?.includes("a\u00a0host\u00a0of\u00a0rookery\u00a0webdev"),
    )
    // The editor fills the view: not a box of a few lines.
    const box = await page.locator(".rk-file .monaco-editor").boundingBox()
    if (!box || box.height < 400 || box.width < 700) throw new Error(`the editor is ${box?.width}x${box?.height}`)
    await page.locator(".rk-file .monaco-editor .view-lines").click()
    await page.keyboard.press("Control+End")
    await page.keyboard.type(" Edited.")
    await sees(page, ".rk-file", "Unsaved changes")
    // Ctrl+S saves it through the host, and the editor is clean again.
    await page.keyboard.press("Control+S")
    await page.waitForFunction(() => {
      const save = [...document.querySelectorAll<HTMLButtonElement>(".rk-file button")].find(
        (b) => b.textContent?.trim() === "Save",
      )
      return save?.disabled === true && !document.querySelector(".rk-file")?.textContent?.includes("Unsaved changes")
    })
    // Up the trail, back to the folder; Preview opens the narrow panel beside it.
    await page.locator(".sp-main__head").getByText("web-1", { exact: true }).first().click()
    await page.getByRole("cell", { name: "README.txt", exact: true }).click({ button: "right" })
    await page.getByRole("menuitem", { name: "Preview" }).click()
    await page.locator(".sp-area__side .monaco-editor .view-lines").waitFor({ timeout: 60_000 })
    await page.locator(".sp-area__side").getByRole("button", { name: "Close" }).click()
  })

  await step(page, "a folder drills in as a segment of the trail", async () => {
    await page.getByRole("cell", { name: "notes", exact: true }).dblclick()
    await sees(page, ".sp-main__head", "web-1", "notes")
    await sees(page, area, "todo.txt")
    // Up the trail, back to the host's own Files.
    await page.locator(".sp-main__head").getByText("web-1", { exact: true }).first().click()
    await sees(page, area, "README.txt")
  })

  // The host's gopls, through rookeryd and the hub: a type error in a Go file shows as a squiggle, with the server
  // named in the editor's row. webdev declares the gopls on this machine's PATH; without one the step is skipped.
  const gopls = Bun.spawnSync(["sh", "-c", 'command -v gopls >/dev/null || test -x "$(go env GOPATH)/bin/gopls"']).exitCode === 0
  if (!gopls) log("skip a Go file's diagnostics from gopls: gopls is not installed")
  else {
    await step(page, "a Go file shows gopls's diagnostics", async () => {
      // Ctrl+L makes the path bar a field to type a path in.
      await page.keyboard.press("Control+L")
      await page.getByLabel("Path").fill(`${info.root}/proj`)
      await page.keyboard.press("Enter")
      await sees(page, area, "go.mod", "main.go")
      await page.getByRole("cell", { name: "main.go", exact: true }).dblclick()
      await page.locator(".monaco-editor .view-lines").waitFor({ timeout: 60_000 })
      await page.waitForFunction(() => document.body.textContent?.includes("gopls"), null, { timeout: 90_000 })
      await page.locator(".monaco-editor .squiggly-error").first().waitFor({ timeout: 90_000 })
      await page.locator(".sp-main__head").getByText("web-1", { exact: true }).first().click()
    })
  }

  await step(page, "the profile editor: a feature's config from its stored definition, checked and saved", async () => {
    await thingView(page, "Set up", "Profile")
    // webdev stores web-1's profile (docker/engine) as revision 1.
    await sees(page, area, "Revision 1")
    await page.getByRole("radio", { name: "Workstation" }).click()
    await page.getByRole("searchbox", { name: "Find a feature" }).fill("restic")
    await page.getByRole("switch", { name: "Use Backups" }).click()
    // The form is backup/restic's Config, with its labels and defaults.
    await sees(page, area, "Repository", "System paths", "Daily snapshots kept")
    await page.getByLabel("Repository").fill("rclone:b2:rk-console/web-1")
    await page.getByRole("button", { name: "Profile actions" }).click()
    await page.getByRole("menuitem", { name: "Check" }).click()
    await sees(page, area, "The profile is valid")
    await page.getByRole("button", { name: "Save", exact: true }).click()
    await sees(page, '[role="dialog"]', "Saved revision 2. Apply it now?")
    await page.getByRole("dialog").getByRole("button", { name: "Later" }).click()
    await sees(page, area, "Revision 2")
  })

  await step(page, "a grant on web-1", async () => {
    await thingView(page, "Set up", "Access")
    await page.getByRole("button", { name: "Grant", exact: true }).click()
    const dlg = page.getByRole("dialog")
    await dlg.getByLabel("Who").fill("mo")
    await dlg.getByRole("button", { name: "Grant", exact: true }).click()
    await sees(page, area, "mo", "use")
  })

  await step(page, "add a host: the invite and its join command", async () => {
    await place(page, "Hosts")
    await page.getByRole("button", { name: "Add host" }).click()
    const dlg = page.getByRole("dialog")
    await dlg.getByText("Run a command on it").click()
    await dlg.getByRole("textbox", { name: "Name", exact: true }).fill("db-2")
    await dlg.getByText("Managed", { exact: true }).click()
    await dlg.getByRole("button", { name: "Next" }).click()
    await dlg.getByRole("button", { name: "Make the invite" }).click()
    await sees(page, "[role=dialog]", "Waiting for db-2 to join", "host join")
    await dlg.getByRole("button", { name: "Close" }).click()
    await sees(page, area, "db-2", "pending")
  })

  await step(page, "access: people and groups", async () => {
    await place(page, "People", "People")
    await sees(page, area, "ada")
    await place(page, "People", "Groups")
    await sees(page, area, "Groups")
  })

  await step(page, "the mesh: a person's invite", async () => {
    await place(page, "Mesh")
    await sees(page, area, "10.42.0.0/16", "Certificate authorities")
    await page.getByRole("button", { name: "Invite a machine" }).click()
    const dlg = page.getByRole("dialog")
    await dlg.getByPlaceholder("Ada's laptop").fill("Mo's laptop")
    await dlg.getByRole("button", { name: "Make the invite" }).click()
    await sees(page, "[role=dialog]", "Run this on the machine", "rookery mesh join")
    await dlg.getByRole("button", { name: "Close" }).click()
    await sees(page, area, "Mo's laptop")
  })

  await step(page, "plugins: sources, install and disable", async () => {
    await place(page, "Plugins")
    await sees(page, area, info.plugins, "Incus", "active")
    await page.getByRole("button", { name: "Add a source" }).click()
    const dlg = page.getByRole("dialog")
    await dlg.getByLabel("Where").fill("/srv/rk6-plugins")
    await dlg.getByRole("button", { name: "Add", exact: true }).click()
    await sees(page, area, "/srv/rk6-plugins")
    // Install caddy from its folder source, then turn Incus off.
    await rowMenu(page, info.plugins, "Install plugins")
    await page.getByRole("dialog").getByRole("button", { name: "Review", exact: true }).click()
    await sees(page, '[role="dialog"]', "machines:apply")
    await page.getByRole("dialog").getByRole("button", { name: "Install", exact: true }).click()
    await sees(page, '[role="dialog"]', "Installed", "caddy 1.0.0 installed")
    await page.getByRole("dialog").getByRole("button", { name: "Close" }).click()
    await sees(page, area, "Caddy")
    await rowMenu(page, "Incus", "Disable")
    await sees(page, area, "disabled")
  })

  await step(page, "machines: forge-1's provisioners make one, and delete it", async () => {
    await place(page, "Provisioners")
    await sees(page, area, "Docker container", "Incus container", ".prov.docker.container")
    await place(page, "Machines")
    await sees(page, area, "No machines yet")
    await page.getByRole("button", { name: "Make a machine" }).click()
    const dlg = page.getByRole("dialog").last()
    await dlg.getByRole("button", { name: /^Docker container/ }).click()
    await dlg.getByRole("button", { name: "Next" }).click()
    await dlg.getByLabel(/^Name/).fill("box-1")
    await dlg.getByText("None", { exact: true }).click()
    await dlg.getByRole("button", { name: "Next" }).click()
    await dlg.getByRole("button", { name: "Make it" }).click()
    await sees(page, '[role="dialog"]', "box-1 is ready")
    await dlg.getByRole("button", { name: "Close" }).click()
    await sees(page, area, "box-1", "running")
    await rowMenu(page, "box-1", "Delete")
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click()
    await sees(page, area, "No machines yet")
  })

  await step(page, "jobs show what the plugins did", async () => {
    await place(page, "Activity", "Jobs")
    await sees(page, area, "plugins.read")
  })

  await step(page, "audit records the changes", async () => {
    await place(page, "Activity", "Audit")
    await sees(page, area, "rookery.")
  })

  if (errors.length) throw new Error(`errors on the page:\n${errors.join("\n")}`)
  await ctx.close()
}

/** The same page told to trust another root: the hull refuses the module and no place appears. */
async function wrongRoot(browser: Browser, info: Info) {
  const ctx = await browser.newContext()
  await ctx.addInitScript(() => localStorage.setItem("sparrow.ui.mode", "console"))
  const page = await ctx.newPage()
  await step(page, "under another root key the module is refused", async () => {
    await page.goto(`${info.url}?rootKey=${"ab".repeat(32)}`)
    // Connected: the hub's own overview lists rookery.console, and no module of it runs.
    await sees(page, "body", "rookery.console")
    const loaded = await page.evaluate(() => (window as any).__sparrowHull.loadedModules().length)
    if (loaded !== 0) throw new Error(`${loaded} modules loaded under a wrong root`)
    if ((await sideRow(page, "Hosts").count()) !== 0) throw new Error("the console's places are there")
  })
  await ctx.close()
}

const bin = await build()
const server = await start(bin)
let code = 0
const browser = await chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_CHROMIUM || undefined })
const tb = Date.now()
try {
  await run(browser, server.info)
  await wrongRoot(browser, server.info)
  log(`\nall ${results.length} steps passed; the browser part took ${since(tb)}, everything ${since(t0)}`)
} catch {
  code = 1
  log(`\nwebdev's log:\n${server.stderr().slice(-3000)}`)
} finally {
  await browser.close()
  if (!process.argv.includes("--keep")) await server.stop()
}
process.exit(code)
