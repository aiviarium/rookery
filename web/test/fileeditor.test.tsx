// A file on a host in the editor: opened, dirty, saved with the SHA-256 it was read at, and what happens when the
// file changed on the host (a conflict on save, a change noticed by the watch). The editor is the text area the view
// keeps where the code module can't load; Monaco itself is in e2e/code.ts.

import { expect, describe as group, test } from "bun:test"
import type { FileInfo } from "../src/api"
import { RpcError } from "../src/rpc"
import { FileEditor, type FileStore, sha256 } from "../src/views/fileeditor"
import { draw, until } from "./render"

const enc = new TextEncoder()
const info = (n: number, at = 1): FileInfo => ({
  path: "/srv/a.txt",
  kind: "file",
  size: n,
  mode: 0o644,
  modifiedAt: new Date(at * 1000),
})

/** A host's file: its text, a version that moves on every write from elsewhere, and the writes it saw. */
function host(initial: string) {
  const f = { text: initial, at: 1, writes: [] as { text: string; ifMatch?: Uint8Array }[] }
  const store: FileStore = {
    read: async () => {
      const data = enc.encode(f.text)
      return { info: info(data.length, f.at), sha256: (await sha256(data))!, data }
    },
    stat: async () => info(enc.encode(f.text).length, f.at),
    write: async (data, ifMatch) => {
      const now = (await sha256(enc.encode(f.text)))!
      if (ifMatch && Buffer.compare(ifMatch, now) !== 0) throw new RpcError(10, "a.txt changed since it was read")
      f.text = new TextDecoder().decode(data)
      f.at++
      f.writes.push({ text: f.text, ifMatch })
      return info(data.length, f.at)
    },
  }
  return { f, store }
}

const area = (el: HTMLElement) => el.querySelector("textarea")!
const type = (el: HTMLElement, v: string) => {
  area(el).value = v
  area(el).dispatchEvent(new Event("input", { bubbles: true }))
}
const button = (el: HTMLElement, name: string) =>
  [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === name) as HTMLButtonElement | undefined

group("FileEditor", () => {
  test("opens the file, shows it dirty after an edit, and saves with the hash it read", async () => {
    const h = host("one")
    const d = draw((ctx) => () => <FileEditor ctx={ctx} store={h.store} path="/srv/a.txt" writable watch={0} />)
    await until(() => d.el.querySelector("textarea") !== null, "the editor")
    expect(area(d.el).value).toBe("one")
    expect(d.el.querySelector("[data-file=clean]")).not.toBeNull()
    type(d.el, "two")
    await until(() => d.el.querySelector("[data-file=dirty]") !== null, "the dirty state")
    button(d.el, "Save")!.click()
    await until(() => h.f.writes.length === 1, "the write")
    expect(h.f.text).toBe("two")
    expect(h.f.writes[0]!.ifMatch).toEqual(await sha256(enc.encode("one")))
    await until(() => d.el.querySelector("[data-file=clean]") !== null, "clean again")
    // The next save goes with the hash of what was saved.
    type(d.el, "three")
    await until(() => d.el.querySelector("[data-file=dirty]") !== null, "dirty again")
    button(d.el, "Save")!.click()
    await until(() => h.f.writes.length === 2, "the second write")
    expect(h.f.writes[1]!.ifMatch).toEqual(await sha256(enc.encode("two")))
    d.dispose()
  })

  test("a file changed on the host is a conflict, and Overwrite writes anyway", async () => {
    const h = host("one")
    const d = draw((ctx) => () => <FileEditor ctx={ctx} store={h.store} path="/srv/a.txt" writable watch={0} />)
    await until(() => d.el.querySelector("textarea") !== null, "the editor")
    type(d.el, "mine")
    h.f.text = "theirs"
    h.f.at++
    await until(() => button(d.el, "Save") !== undefined, "Save")
    button(d.el, "Save")!.click()
    await until(() => button(d.el, "Overwrite") !== undefined, "the conflict")
    expect(h.f.text).toBe("theirs")
    button(d.el, "Overwrite")!.click()
    await until(() => h.f.text === "mine", "the overwrite")
    expect(h.f.writes.at(-1)!.ifMatch).toBeUndefined()
    d.dispose()
  })

  test("the watch reloads a clean editor and warns a dirty one", async () => {
    const h = host("one")
    const d = draw((ctx) => () => <FileEditor ctx={ctx} store={h.store} path="/srv/a.txt" writable watch={20} />)
    await until(() => d.el.querySelector("textarea") !== null, "the editor")
    h.f.text = "two"
    h.f.at++
    await until(() => area(d.el).value === "two", "the reload")
    type(d.el, "mine")
    h.f.text = "three"
    h.f.at++
    await until(() => d.el.textContent?.includes("The file changed on the host") ?? false, "the warning")
    expect(area(d.el).value).toBe("mine")
    button(d.el, "Discard mine and reload")!.click()
    await until(() => area(d.el).value === "three", "the reload on request")
    d.dispose()
  })

  test("a file that can't be written has no Save, and a long one is read-only", async () => {
    const h = host("one")
    const d = draw((ctx) => () => <FileEditor ctx={ctx} store={h.store} path="/srv/a.txt" writable={false} watch={0} />)
    await until(() => d.el.querySelector("textarea") !== null, "the editor")
    expect(button(d.el, "Save")).toBeUndefined()
    d.dispose()
    const long: FileStore = {
      ...h.store,
      read: async () => ({ info: info(10), sha256: new Uint8Array(32), data: enc.encode("one") }),
    }
    const e = draw((ctx) => () => <FileEditor ctx={ctx} store={long} path="/srv/a.txt" writable watch={0} />)
    await until(() => e.el.textContent?.includes("bigger than one read") ?? false, "the notice")
    expect(button(e.el, "Save")).toBeUndefined()
    e.dispose()
  })
})
