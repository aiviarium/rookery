// The rich-text editor's pieces in happy-dom: the schema, plain text and Markdown in and out, the shortcuts and
// keys, and the view's field. What only a real browser shows (caret, selection, composition, the clipboard) is in
// e2e/editor.ts.

import { expect, describe as group, test } from "bun:test"
import { DOMParser as PMDOMParser } from "prosemirror-model"
import { TextSelection } from "prosemirror-state"
import type { EditorView } from "prosemirror-view"
import { flush } from "solid-js"
import { createField, type Features, pasteSlice } from "../src/editor/field"
import { parseMarkdown, toMarkdown } from "../src/editor/markdown"
import { docFromText, textOf } from "../src/editor/plain"
import { buildSchema, safeHref } from "../src/editor/schema"
import { RichText } from "../src/views/richtext"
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
