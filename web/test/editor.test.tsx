// The rich-text editor's pieces in happy-dom: the schema, plain text and Markdown in and out, the shortcuts and
// keys, and the view's field. What only a real browser shows (caret, selection, composition, the clipboard) is in
// e2e/editor.ts.

import { expect, describe as group, test } from "bun:test"
import { DOMParser as PMDOMParser } from "prosemirror-model"
import { TextSelection } from "prosemirror-state"
import type { EditorView } from "prosemirror-view"
import { flush } from "solid-js"
import { Api } from "../src/api"
import { type Collab, collabPlugins, yjs } from "../src/editor/collab"
import { createField, type Features, pasteSlice } from "../src/editor/field"
import { parseMarkdown, toMarkdown } from "../src/editor/markdown"
import { docFromText, textOf } from "../src/editor/plain"
import { buildSchema, safeHref } from "../src/editor/schema"
import { blobImage, imageProblem } from "../src/views/images"
import { peopleSource } from "../src/views/people"
import { RichText } from "../src/views/richtext"
import { FakeRpc } from "./fake"
import { draw, until } from "./render"

const rich = buildSchema({ formatting: true })
const plain = buildSchema()

function field(value = "", features: Features = {}, more: Parameters<typeof createField>[1] = {}) {
  const el = document.createElement("div")
  document.body.append(el)
  const changes: string[] = []
  const f = createField(el, { value, features, onChange: (v) => changes.push(v), ...more })
  return { f, el, changes, done: () => (f.destroy(), el.remove()) }
}

/** Types text as the browser's input would reach ProseMirror: through handleTextInput, so input rules run. */
function type(view: EditorView, text: string) {
  for (const ch of text) {
    const { from, to } = view.state.selection
    const handled = view.someProp("handleTextInput", (f) => f(view, from, to, ch, () => view.state.tr.insertText(ch, from, to)))
    if (!handled) view.dispatch(view.state.tr.insertText(ch, from, to))
  }
}

/** Runs the command bound to a key, as the keymap would. */
function key(view: EditorView, name: string, init: KeyboardEventInit = {}) {
  const ev = new KeyboardEvent("keydown", { key: name, bubbles: true, cancelable: true, ...init })
  return view.someProp("handleKeyDown", (f) => f(view, ev)) ?? false
}

const mod = { ctrlKey: true }

group("plain text", () => {
  test("a line is a paragraph, and empty lines survive", () => {
    const text = "one\n\n  two  \nthree\n"
    const doc = docFromText(plain, text)
    expect(doc.childCount).toBe(5)
    expect(textOf(doc)).toBe(text)
  })

  test("CRLF becomes LF", () => {
    expect(textOf(docFromText(plain, "a\r\nb\rc"))).toBe("a\nb\nc")
  })

  test("a plain schema has no marks or blocks to hide pasted formatting in", () => {
    const html = document.createElement("div")
    html.innerHTML = "<h1>Title</h1><p><strong>bold</strong> and <em>it</em></p><ul><li>item</li></ul>"
    const doc = PMDOMParser.fromSchema(plain).parse(html)
    expect(Object.keys(plain.marks)).toEqual([])
    expect(textOf(doc)).toBe("Title\nbold and it\nitem")
  })
})

group("markdown", () => {
  const round = (md: string) => toMarkdown(parseMarkdown(rich, md))

  test("round trips headings, lists, quotes, code and marks", () => {
    const md = [
      "# Title",
      "",
      "Some **bold**, *italic*, ~~gone~~ and `code`, with [a link](https://example.com).",
      "",
      "- one",
      "- two",
      "",
      "3. three",
      "4. four",
      "",
      "> quoted",
      "",
      "```sh",
      "echo hi",
      "```",
      "",
      "---",
    ].join("\n")
    expect(round(md)).toBe(md)
  })

  test("headings below three become three", () => {
    expect(round("##### small")).toBe("### small")
  })

  test("HTML stays text", () => {
    expect(textOf(parseMarkdown(rich, "<b>x</b>"))).toBe("<b>x</b>")
  })

  test("script links are dropped, web ones kept", () => {
    expect(safeHref("javascript:alert(1)")).toBe(false)
    expect(safeHref(" JavaScript:alert(1)")).toBe(false)
    expect(safeHref("https://example.com")).toBe(true)
    expect(safeHref("/relative")).toBe(true)
    const doc = parseMarkdown(rich, "[x](javascript:alert(1))")
    let linked = false
    doc.descendants((n) => {
      if (n.marks.some((m) => m.type.name === "link")) linked = true
    })
    expect(linked).toBe(false)
  })

  test("a pasted single paragraph is open, so it joins the caret's paragraph", () => {
    const s = pasteSlice(parseMarkdown(rich, "just **text**"))
    expect([s.openStart, s.openEnd]).toEqual([1, 1])
    const l = pasteSlice(parseMarkdown(rich, "- a\n- b"))
    expect([l.openStart, l.openEnd]).toEqual([0, 0])
  })
})

group("the field", () => {
  test("is a labelled, spellchecked multi-line textbox", () => {
    const { el, done } = field("hi", {}, { label: "Notes" })
    const pm = el.querySelector(".rk-editor")!
    expect(pm.getAttribute("role")).toBe("textbox")
    expect(pm.getAttribute("aria-multiline")).toBe("true")
    expect(pm.getAttribute("aria-label")).toBe("Notes")
    expect(pm.getAttribute("spellcheck")).toBe("true")
    expect(pm.getAttribute("contenteditable")).toBe("true")
    done()
  })

  test("reports changes as text, and setValue does not", () => {
    const { f, changes, done } = field("a")
    f.view.dispatch(f.view.state.tr.insertText("b", 2))
    expect(changes).toEqual(["ab"])
    f.setValue("x\ny")
    expect(f.value()).toBe("x\ny")
    expect(changes).toEqual(["ab"])
    done()
  })

  test("undo and redo by key, and setValue starts a new history", () => {
    const { f, done } = field("")
    type(f.view, "hello")
    expect(f.value()).toBe("hello")
    expect(key(f.view, "z", mod)).toBe(true)
    expect(f.value()).toBe("")
    key(f.view, "z", { ...mod, shiftKey: true })
    expect(f.value()).toBe("hello")
    f.setValue("fresh")
    key(f.view, "z", mod)
    expect(f.value()).toBe("fresh")
    done()
  })

  test("Enter splits the paragraph; Tab is left to move focus", () => {
    const { f, done } = field("ab")
    f.view.dispatch(f.view.state.tr.setSelection(TextSelection.create(f.view.state.doc, 2)))
    key(f.view, "Enter")
    expect(f.value()).toBe("a\nb")
    expect(key(f.view, "Tab")).toBe(false)
    done()
  })

  test("read-only is not editable and says so", () => {
    const { f, el, done } = field("x", {}, { readOnly: true })
    const pm = el.querySelector(".rk-editor")!
    expect(pm.getAttribute("contenteditable")).toBe("false")
    expect(pm.getAttribute("aria-readonly")).toBe("true")
    f.setReadOnly(false)
    expect(pm.getAttribute("contenteditable")).toBe("true")
    done()
  })

  test("the placeholder shows only while empty", () => {
    const { f, el, done } = field("", {}, { placeholder: "Write here" })
    expect(el.querySelector("[data-placeholder]")?.getAttribute("data-placeholder")).toBe("Write here")
    type(f.view, "x")
    expect(el.querySelector("[data-placeholder]")).toBeNull()
    done()
  })

  test("without formatting, formatting keys and shortcuts do nothing", () => {
    const { f, done } = field("")
    type(f.view, "# **a** ")
    expect(f.value()).toBe("# **a** ")
    f.view.dispatch(f.view.state.tr.setSelection(TextSelection.create(f.view.state.doc, 1, 4)))
    expect(key(f.view, "b", mod)).toBe(false)
    done()
  })
})

group("formatting and shortcuts", () => {
  const all: Features = { formatting: true, shortcuts: true, markdown: true }

  test("block shortcuts", () => {
    const cases: [string, string][] = [
      ["# Title", "# Title"],
      ["### Small", "### Small"],
      ["- item", "- item"],
      ["* item", "- item"],
      ["1. first", "1. first"],
      ["> said", "> said"],
      ["```js ", "```js\n\n```"],
    ]
    for (const [typed, md] of cases) {
      const { f, done } = field("", all)
      type(f.view, typed)
      expect(f.value()).toBe(md)
      done()
    }
  })

  test("--- becomes a rule with a paragraph after it", () => {
    const { f, done } = field("", all)
    type(f.view, "---next")
    expect(f.value()).toBe("---\n\nnext")
    done()
  })

  test("mark shortcuts close on the last delimiter and leave the mark off", () => {
    const cases: [string, string][] = [
      ["a **b** c", "a **b** c"],
      ["a *b* c", "a *b* c"],
      ["a _b_ c", "a *b* c"],
      ["a ~~b~~ c", "a ~~b~~ c"],
      ["a `b` c", "a `b` c"],
    ]
    for (const [typed, md] of cases) {
      const { f, done } = field("", all)
      type(f.view, typed)
      expect(f.value()).toBe(md)
      // The mark is in the document, not typed stars.
      expect(f.view.state.doc.textContent).toBe("a b c")
      done()
    }
  })

  test("no mark inside a word's underscores, or with spaces inside the stars", () => {
    const { f, done } = field("", all)
    type(f.view, "snake_case_name and * not *")
    expect(f.view.state.doc.textContent).toBe("snake_case_name and * not *")
    done()
  })

  test("Backspace right after a shortcut takes it back", () => {
    const { f, done } = field("", all)
    type(f.view, "# ")
    expect(f.view.state.doc.firstChild!.type.name).toBe("heading")
    key(f.view, "Backspace")
    expect(f.view.state.doc.firstChild!.type.name).toBe("paragraph")
    expect(f.view.state.doc.textContent).toBe("# ")
    done()
  })

  test("formatting keys", () => {
    const { f, done } = field("word", { formatting: true, markdown: true })
    f.view.dispatch(f.view.state.tr.setSelection(TextSelection.create(f.view.state.doc, 1, 5)))
    key(f.view, "b", mod)
    expect(f.value()).toBe("**word**")
    key(f.view, "i", mod)
    expect(f.value()).toBe("***word***")
    key(f.view, "2", { ...mod, altKey: true })
    expect(f.value()).toBe("## ***word***")
    done()
  })

  test("Tab indents inside a list only", () => {
    const { f, done } = field("- a\n- b", { formatting: true, markdown: true })
    const end = f.view.state.doc.content.size - 3
    f.view.dispatch(f.view.state.tr.setSelection(TextSelection.create(f.view.state.doc, end)))
    expect(key(f.view, "Tab")).toBe(true)
    expect(f.value()).toBe("- a\n  - b")
    key(f.view, "Tab", { shiftKey: true })
    expect(f.value()).toBe("- a\n- b")
    done()
  })

  test("shortcuts can be off while formatting is on", () => {
    const { f, done } = field("", { formatting: true, markdown: true })
    type(f.view, "# a")
    expect(f.view.state.doc.firstChild!.type.name).toBe("paragraph")
    done()
  })
})

group("RichText in a view", () => {
  test("keeps a working text area when the editor can't load", async () => {
    let got = ""
    const d = draw(() => () => <RichText ctx={{} as never} label="About" value="hi" onChange={(v) => (got = v)} />)
    await until(() => d.el.querySelector("[data-richtext=plain]") !== null, "the plain fallback")
    const ta = d.el.querySelector("textarea")!
    expect(ta.readOnly).toBe(false)
    ta.value = "hello"
    ta.dispatchEvent(new Event("input", { bubbles: true }))
    expect(got).toBe("hello")
    d.dispose()
  })

  test("swaps in the editor once its module loads, and follows a new value", async () => {
    let got = ""
    const [value, setValue] = (await import("solid-js")).createSignal("# Hi")
    const d = draw((ctx) => () => (
      <RichText
        ctx={{ ...ctx, editor: async () => ({ createField }) }}
        label="About"
        value={value()}
        onChange={(v) => (got = v)}
        features={{ formatting: true, markdown: true }}
      />
    ))
    await until(() => d.el.querySelector(".rk-editor") !== null, "the editor")
    flush()
    expect(d.el.querySelector("textarea")).toBeNull()
    expect(d.el.querySelector(".rk-editor h1")?.textContent).toBe("Hi")
    setValue("plain")
    await until(() => d.el.querySelector(".rk-editor p")?.textContent === "plain", "the new value")
    expect(got).toBe("")
    d.dispose()
  })
})

group("mentions", () => {
  const people = [
    { uri: "user://0123456789abcdef0123456789abcdef", label: "Ada Lovelace", detail: "@ada" },
    { uri: "user://fedcba9876543210fedcba9876543210", label: "Alan Turing", detail: "@alan" },
  ]
  const source = { search: async (q: string) => people.filter((p) => p.label.toLowerCase().includes(q.toLowerCase())) }
  const md: Features = { formatting: true, markdown: true, mentions: true }
  const listbox = () => document.querySelector<HTMLElement>(".rk-suggest")
  const options = () => [...document.querySelectorAll(".rk-suggest [role=option]")].map((o) => o.textContent)
  const settle = () => new Promise((r) => setTimeout(r, 0))

  test("Markdown keeps a mention as a link to its URI", () => {
    const s = buildSchema({ formatting: true, mentions: true })
    const text = "Ask [Ada Lovelace](user://0123456789abcdef0123456789abcdef) first"
    const doc = parseMarkdown(s, text)
    const m = doc.firstChild!.child(1)
    expect(m.type.name).toBe("mention")
    expect(m.attrs).toEqual({ uri: "user://0123456789abcdef0123456789abcdef", label: "Ada Lovelace" })
    expect(toMarkdown(doc)).toBe(text)
  })

  test("without mentions, an entity link stays text and a web link a link", () => {
    expect(textOf(parseMarkdown(rich, "[Ada](user://01)"))).toBe("[Ada](user://01)")
    const s = buildSchema({ formatting: true, mentions: true })
    expect(parseMarkdown(s, "[x](https://example.com)").firstChild!.firstChild!.marks[0]!.type.name).toBe("link")
  })

  test("@ at a word's start opens the list; Enter picks", async () => {
    const { f, changes, done } = field("", md, { mentions: source })
    type(f.view, "hi @ad")
    await settle()
    expect(listbox()!.hidden).toBe(false)
    expect(f.view.dom.getAttribute("aria-expanded")).toBe("true")
    expect(options()).toEqual(["ALAda Lovelace@ada"])
    expect(key(f.view, "Enter")).toBe(true)
    expect(f.value()).toBe("hi [Ada Lovelace](user://0123456789abcdef0123456789abcdef) ")
    expect(changes.at(-1)).toBe(f.value())
    expect(listbox()!.hidden).toBe(true)
    done()
  })

  test("Enter while the search is out waits for it and picks the first match", async () => {
    // A search that answers when the test says so.
    let answer = () => {}
    const slow = { search: (q: string) => new Promise<typeof people>((r) => (answer = () => void source.search(q).then(r))) }
    const { f, done } = field("", md, { mentions: slow })
    type(f.view, "hi @ad")
    expect(listbox()!.getAttribute("aria-busy")).toBe("true")
    expect(key(f.view, "Enter")).toBe(true)
    expect(f.view.state.doc.childCount).toBe(1)
    answer()
    await settle()
    await settle()
    expect(f.value()).toBe("hi [Ada Lovelace](user://0123456789abcdef0123456789abcdef) ")
    expect(listbox()!.hidden).toBe(true)
    done()
  })

  test("Enter while the search is out, then nothing matches: no new line", async () => {
    let answer: () => void = () => {}
    const slow = { search: () => new Promise<typeof people>((r) => (answer = () => r([]))) }
    const { f, done } = field("", md, { mentions: slow })
    type(f.view, "@zz")
    expect(key(f.view, "Enter")).toBe(true)
    answer()
    await settle()
    expect(f.value()).toBe("@zz")
    expect(f.view.state.doc.childCount).toBe(1)
    done()
  })

  test("arrows move, Escape closes until the caret leaves", async () => {
    const { f, done } = field("", md, { mentions: source })
    type(f.view, "@a")
    await settle()
    expect(options().length).toBe(2)
    key(f.view, "ArrowDown")
    expect(document.querySelector(".rk-suggest [aria-selected=true]")!.textContent).toContain("Alan")
    expect(key(f.view, "Escape")).toBe(true)
    expect(listbox()!.hidden).toBe(true)
    type(f.view, "l")
    expect(listbox()!.hidden).toBe(true)
    key(f.view, "Enter")
    expect(f.view.state.doc.childCount).toBe(2)
    done()
  })

  test("not in an email address or inline code", async () => {
    const { f, done } = field("", md, { mentions: source })
    type(f.view, "ada@ex")
    await settle()
    expect(listbox()?.hidden ?? true).toBe(true)
    done()
  })

  test("a click picks", async () => {
    const { f, done } = field("", md, { mentions: source })
    type(f.view, "@tur")
    await settle()
    document.querySelector<HTMLElement>(".rk-suggest [role=option]")!.click()
    expect(f.value()).toBe("[Alan Turing](user://fedcba9876543210fedcba9876543210) ")
    done()
  })

  test("in plain text a mention is its name", () => {
    const s = buildSchema({ mentions: true })
    const doc = s.node("doc", null, [
      s.node("paragraph", null, [s.text("to "), s.node("mention", { uri: "user://01", label: "Ada" })]),
    ])
    expect(textOf(doc)).toBe("to @Ada")
  })

  test("people come from Users.search, as user:// URIs, without disabled people", async () => {
    const fake = new FakeRpc()
    const calls: unknown[] = []
    fake.on("rookery.users", "Users.search", (input) => {
      calls.push(input)
      return [
        {
          id: "01234567-89ab-cdef-0123-456789abcdef",
          name: "Ada",
          handle: "ada",
          disabled: false,
          groups: [],
          principal: "user:a",
          createdAt: new Date(),
        },
        {
          id: "11111111-89ab-cdef-0123-456789abcdef",
          name: "Gone",
          disabled: true,
          groups: [],
          principal: "user:g",
          createdAt: new Date(),
        },
      ]
    })
    const src = peopleSource({ api: new Api(fake) } as never)!
    expect(await src.search("  ")).toEqual([])
    const found = await src.search("ad")
    expect(found.map((m) => [m.uri, m.label, m.detail])).toEqual([["user://0123456789abcdef0123456789abcdef", "Ada", "@ada"]])
    expect(calls).toEqual([{ text: "ad", limit: 8 }])
    expect(found[0]!.picture).toBeUndefined()
  })

  test("a person's picture comes from their avatar blob when the hub keeps blobs", async () => {
    const fake = new FakeRpc(undefined, ["rookery.users", "rookery.blobs"])
    fake.on("rookery.users", "Users.search", () => [
      {
        id: "01234567-89ab-cdef-0123-456789abcdef",
        name: "Ada",
        avatar: "av1",
        disabled: false,
        groups: [],
        principal: "user:a",
        createdAt: new Date(),
      },
    ])
    fake.on("rookery.blobs", "Blobs.get", () => ({
      id: "av1",
      name: "a.svg",
      contentType: "image/svg+xml",
      size: 10,
      sha256: new Uint8Array(),
      createdAt: new Date(),
      createdBy: "user:a",
    }))
    const [ada] = await peopleSource({ api: new Api(fake) } as never)!.search("ad")
    expect(typeof ada!.picture).toBe("function")
    // Not an image type a picture may be: initials stay.
    expect(await ada!.picture!()).toBeUndefined()
  })
})

group("blocks", () => {
  const md: Features = { formatting: true, markdown: true, shortcuts: true, blocks: true, slash: true }
  const blocks = buildSchema({ formatting: true, blocks: true })
  const options = () => [...document.querySelectorAll(".rk-suggest [role=option]")].map((o) => (o as HTMLElement).dataset.key)
  const shown = () => !(document.querySelector<HTMLElement>(".rk-suggest")?.hidden ?? true)

  test("Markdown keeps callouts, to-dos, tables and images as GitHub writes them", () => {
    const text = [
      "> [!WARNING]",
      "> Careful **now**",
      "",
      "- [ ] one",
      "- [x] two",
      "",
      "| a | b |",
      "| --- | --- |",
      "| 1 | x \\| y |",
      "",
      "![cat](https://example.com/c.png)",
    ].join("\n")
    const doc = parseMarkdown(blocks, text)
    expect(doc.content.content.map((n) => n.type.name)).toEqual(["callout", "task_list", "table", "image"])
    expect(doc.child(0).attrs.tone).toBe("warning")
    expect(doc.child(1).child(1).attrs.checked).toBe(true)
    expect(toMarkdown(doc)).toBe(text)
  })

  test("without blocks, a to-do is a list item and an image its text", () => {
    const doc = parseMarkdown(rich, "- [ ] one\n\n![cat](https://example.com/c.png)")
    expect(doc.child(0).type.name).toBe("bullet_list")
    expect(textOf(doc)).toContain("cat")
    expect(rich.nodes.table).toBeUndefined()
  })

  test("an image from an unsafe address is left out", () => {
    const doc = parseMarkdown(blocks, "![x](javascript:alert(1))")
    expect(doc.firstChild?.type.name).not.toBe("image")
  })

  test("/ lists the blocks, a word narrows them, Enter makes one", () => {
    const { f, done } = field("", md)
    type(f.view, "/")
    expect(shown()).toBe(true)
    expect(options()).toEqual([
      "text",
      "h1",
      "h2",
      "h3",
      "bullets",
      "numbers",
      "todo",
      "quote",
      "callout",
      "warning",
      "code",
      "table",
      "divider",
    ])
    type(f.view, "head")
    expect(options()).toEqual(["h1", "h2", "h3"])
    key(f.view, "ArrowDown")
    expect(key(f.view, "Enter")).toBe(true)
    type(f.view, "Plan")
    expect(f.value()).toBe("## Plan")
    done()
  })

  test("the menu hides when nothing matches and leaves Enter to the field", () => {
    const { f, done } = field("", md)
    type(f.view, "/zzz")
    expect(shown()).toBe(false)
    key(f.view, "Enter")
    expect(f.view.state.doc.childCount).toBe(2)
    expect(f.value()).toBe("/zzz")
    done()
  })

  test("a / inside a word opens nothing", () => {
    const { f, done } = field("", md)
    type(f.view, "and/or")
    expect(shown()).toBe(false)
    done()
  })

  test("the menu makes a table with a header row, and Tab moves through its cells", () => {
    const { f, done } = field("", md)
    type(f.view, "/table")
    key(f.view, "Enter")
    type(f.view, "a")
    key(f.view, "Tab")
    type(f.view, "b")
    expect(f.value().split("\n").slice(0, 2)).toEqual(["| a | b |   |", "| --- | --- | --- |"])
    done()
  })

  test("a to-do: [] starts one, Enter makes the next, Mod-Enter ticks it, the box toggles it", () => {
    const { f, el, done } = field("", md)
    type(f.view, "[] one")
    expect(f.value()).toBe("- [ ] one")
    key(f.view, "Enter")
    type(f.view, "two")
    key(f.view, "Enter", mod)
    expect(f.value()).toBe("- [ ] one\n- [x] two")
    el.querySelector<HTMLInputElement>(".rk-task input")!.click()
    expect(f.value()).toBe("- [x] one\n- [x] two")
    done()
  })

  test("Image appears with an image source and inserts what it returns", async () => {
    const images = { pick: async () => ({ src: "https://example.com/a.png", alt: "a" }) }
    const { f, done } = field("", md, { images })
    type(f.view, "/ima")
    expect(options()).toEqual(["image"])
    key(f.view, "Enter")
    await new Promise((r) => setTimeout(r, 0))
    expect(f.value()).toBe("![a](https://example.com/a.png)")
    done()
  })

  test("blocks and the menu are off unless asked for", () => {
    const { f, done } = field("", { formatting: true, markdown: true })
    type(f.view, "/")
    expect(shown()).toBe(false)
    expect(f.schema.nodes.task_list).toBeUndefined()
    done()
  })
})

group("moving blocks", () => {
  const md: Features = { formatting: true, markdown: true, blocks: true, drag: true }
  const at = (f: ReturnType<typeof field>["f"], text: string) => {
    let pos = -1
    f.view.state.doc.descendants((n, p) => {
      if (pos < 0 && n.isText && n.text?.includes(text)) pos = p + n.text.indexOf(text)
      return pos < 0
    })
    f.view.dispatch(f.view.state.tr.setSelection(TextSelection.create(f.view.state.doc, pos)))
  }
  const up = { ctrlKey: true, shiftKey: true }

  test("Mod-Shift-Up and Down move the caret's block, and the caret goes with it", () => {
    const { f, done } = field("one\n\ntwo\n\n# three", md)
    at(f, "three")
    expect(key(f.view, "ArrowUp", up)).toBe(true)
    expect(f.value()).toBe("one\n\n# three\n\ntwo")
    expect(key(f.view, "ArrowUp", up)).toBe(true)
    expect(f.value()).toBe("# three\n\none\n\ntwo")
    expect(f.view.state.selection.$from.parent.textContent).toBe("three")
    expect(key(f.view, "ArrowUp", up)).toBe(false)
    key(f.view, "ArrowDown", up)
    expect(f.value()).toBe("one\n\n# three\n\ntwo")
    done()
  })

  test("inside a list they move the list item", () => {
    const { f, done } = field("- [ ] a\n- [x] b\n\nafter", md)
    at(f, "b")
    key(f.view, "ArrowUp", up)
    expect(f.value()).toBe("- [x] b\n- [ ] a\n\nafter")
    done()
  })

  test("undo puts a moved block back", () => {
    const { f, done } = field("one\n\ntwo", md)
    at(f, "two")
    key(f.view, "ArrowUp", up)
    key(f.view, "z", mod)
    expect(f.value()).toBe("one\n\ntwo")
    done()
  })

  test("off unless asked for", () => {
    const { f, el, done } = field("one\n\ntwo", { formatting: true, markdown: true })
    at(f, "two")
    expect(key(f.view, "ArrowUp", up)).toBe(false)
    expect(el.querySelector(".rk-drag-handle")).toBeNull()
    done()
  })
})

group("editing together", () => {
  const { Y } = yjs
  const md: Features = { formatting: true, markdown: true, shortcuts: true, blocks: true, mentions: true }
  const tick = () => new Promise((r) => setTimeout(r, 5))
  const bind = (c: Collab) => ({ plugins: collabPlugins(c) })

  /** Two documents that pass each update to the other, as a provider would. */
  function pair() {
    const a = new Y.Doc()
    const b = new Y.Doc()
    a.on("update", (u: Uint8Array, origin: unknown) => origin !== "peer" && Y.applyUpdate(b, u, "peer"))
    b.on("update", (u: Uint8Array, origin: unknown) => origin !== "peer" && Y.applyUpdate(a, u, "peer"))
    return { a, b }
  }

  test("what one field types, the other shows", async () => {
    const { a, b } = pair()
    const one = field("", md, { collab: bind({ fragment: a.getXmlFragment("prosemirror") }) })
    const two = field("", md, { collab: bind({ fragment: b.getXmlFragment("prosemirror") }) })
    await tick()
    one.f.setValue("# Plan\n\n- [ ] seeds\n\nAsk [Ada](user://0123456789abcdef0123456789abcdef)")
    await tick()
    expect(two.f.value()).toBe("# Plan\n\n- [ ] seeds\n\nAsk [Ada](user://0123456789abcdef0123456789abcdef)")
    expect(two.changes.at(-1)).toBe(two.f.value())
    one.done()
    two.done()
  })

  test("a field opened on a document with content shows it, and not its own value", async () => {
    const { a, b } = pair()
    const one = field("", md, { collab: bind({ fragment: a.getXmlFragment("prosemirror") }) })
    await tick()
    one.f.setValue("already here")
    const two = field("ignored", md, { collab: bind({ fragment: b.getXmlFragment("prosemirror") }) })
    await tick()
    expect(two.f.value()).toBe("already here")
    one.done()
    two.done()
  })

  test("undo takes back only this person's change", async () => {
    const { a, b } = pair()
    const one = field("", md, { collab: bind({ fragment: a.getXmlFragment("prosemirror") }) })
    const two = field("", md, { collab: bind({ fragment: b.getXmlFragment("prosemirror") }) })
    await tick()
    type(one.f.view, "mine")
    await new Promise((r) => setTimeout(r, 600))
    two.f.view.dispatch(two.f.view.state.tr.insertText(" theirs", two.f.view.state.doc.content.size - 1))
    await tick()
    expect(one.f.value()).toBe("mine theirs")
    key(one.f.view, "z", mod)
    await tick()
    expect(one.f.value()).toBe(" theirs")
    expect(two.f.value()).toBe(" theirs")
    one.done()
    two.done()
  })
})

group("a shared document in a view", () => {
  test("RichText loads the collab module only for a shared field, and shows the document", async () => {
    const doc = new yjs.Y.Doc()
    const seed = field(
      "",
      { formatting: true, markdown: true },
      { collab: { plugins: collabPlugins({ fragment: doc.getXmlFragment("prosemirror") }) } },
    )
    await new Promise((r) => setTimeout(r, 5))
    seed.f.setValue("# Shared")
    let loads = 0
    const collab = async () => {
      loads++
      return { bind: (c: Collab) => ({ plugins: collabPlugins(c) }), yjs }
    }
    const d = draw((ctx) => () => (
      <>
        <RichText ctx={{ ...ctx, editor: async () => ({ createField }), collab }} label="Plain" value="mine" />
        <RichText
          ctx={{ ...ctx, editor: async () => ({ createField }), collab }}
          label="Shared"
          value="ignored"
          features={{ formatting: true, markdown: true }}
          collab={{ fragment: doc.getXmlFragment("prosemirror") }}
        />
      </>
    ))
    await until(() => d.el.querySelector(".rk-editor h1")?.textContent === "Shared", "the shared document")
    expect(loads).toBe(1)
    d.dispose()
    seed.done()
  })
})

group("kept images", () => {
  const md: Features = { formatting: true, markdown: true, blocks: true, slash: true }
  const blocks = buildSchema({ formatting: true, blocks: true })

  test("an image at /blobs/<id> is the blob blob://<id>, and keeps its address in Markdown", () => {
    const doc = parseMarkdown(blocks, "![cat](/blobs/abc123)")
    expect(doc.firstChild!.attrs).toMatchObject({ src: "/blobs/abc123", blob: "blob://abc123", alt: "cat" })
    expect(toMarkdown(doc)).toBe("![cat](/blobs/abc123)")
  })

  test("a kept image is drawn from what the source resolves", async () => {
    const asked: string[] = []
    const images = {
      pick: async () => undefined,
      resolve: async (b: string) => {
        asked.push(b)
        return "data:image/png;base64,AA=="
      },
    }
    const { el, done } = field("![cat](/blobs/abc123)", md, { images })
    await new Promise((r) => setTimeout(r, 0))
    expect(asked).toEqual(["blob://abc123"])
    expect(el.querySelector("figure.rk-image img")!.getAttribute("src")).toBe("data:image/png;base64,AA==")
    done()
  })

  test("with uploads the menu offers Image and Image from address", () => {
    const images = { pick: async () => undefined, upload: async () => undefined }
    const { f, done } = field("", md, { images })
    type(f.view, "/ima")
    expect([...document.querySelectorAll(".rk-suggest [role=option]")].map((o) => (o as HTMLElement).dataset.key)).toEqual([
      "image",
      "image-url",
    ])
    done()
  })

  test("an uploaded file is written as the documents write a blob", () => {
    expect(blobImage("abc", "garden.photo.png")).toEqual({ src: "/blobs/abc", alt: "garden.photo", blob: "blob://abc" })
    expect(imageProblem({ type: "image/svg+xml", size: 10 })).toContain("PNG")
    expect(imageProblem({ type: "image/png", size: 11 << 20 })).toContain("10 MB")
    expect(imageProblem({ type: "image/PNG", size: 10 })).toBeUndefined()
  })
})
