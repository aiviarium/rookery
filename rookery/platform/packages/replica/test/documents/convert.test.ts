// Conversions and server-side edits, on the shared schema in @aiviarium/magpie-docs.
import { describe, expect, test } from "bun:test"
import { contentOf, type PMNode, parseMarkdown, schema, toMarkdown } from "@aiviarium/magpie-docs"
import * as Y from "yjs"
import { applyEdits, convert, type EditOp, InvalidContent, textBlocks } from "../../src/documents/edit"
import { FRAGMENT, insertBlocks, toJSON } from "../../src/documents/json"
import { blocksOfState, clientIdOf, initialState } from "../../src/documents/server"

const blocks = (md: string): PMNode[] => {
  const b = contentOf(parseMarkdown(md).toJSON())
  return b.length === 1 && b[0]?.type === "paragraph" && !b[0].content ? [] : b
}
const doc = (b: PMNode[]) => schema.nodeFromJSON({ type: "doc", content: b })
const md = (f: Y.XmlFragment) => toMarkdown(schema.nodeFromJSON(toJSON(f)))

function roundtrip(input: PMNode[]): PMNode {
  const d = new Y.Doc()
  const f = d.getXmlFragment(FRAGMENT)
  Y.transact(d, () => insertBlocks(f, 0, input))
  return toJSON(f)
}

function fragmentOf(src: string): { d: Y.Doc; f: Y.XmlFragment } {
  const d = new Y.Doc()
  const f = d.getXmlFragment(FRAGMENT)
  Y.transact(d, () => insertBlocks(f, 0, blocks(src)))
  return { d, f }
}

describe("schema", () => {
  test("JSON survives Yjs", () => {
    const input: PMNode[] = [
      { type: "heading", attrs: { level: 2 }, content: [{ type: "text", text: "Plan" }] },
      {
        type: "paragraph",
        content: [
          { type: "text", text: "Ask " },
          { type: "text", text: "Ada", marks: [{ type: "strong" }] },
          { type: "text", text: " about " },
          { type: "mention", attrs: { label: "the issue", uri: "issue://1" } },
          { type: "text", text: " now", marks: [{ type: "link", attrs: { href: "https://x.y" } }] },
        ],
      },
      {
        type: "task_list",
        content: [
          {
            type: "task_item",
            attrs: { checked: true },
            content: [{ type: "paragraph", content: [{ type: "text", text: "done" }] }],
          },
        ],
      },
      { type: "paragraph" },
    ]
    const out = roundtrip(input)
    expect(out.content).toEqual(input)
    expect(out.content?.[0]?.attrs?.level).toBe(2)
  })

  test("markdown round-trips through Yjs", () => {
    const src = "# Plan\n\nSome *em* and `code`, a [link](https://x.y).\n\n1. a\n2. b\n"
    const { f } = fragmentOf(src)
    expect(md(f)).toBe(toMarkdown(doc(blocks(src))))
  })
})

describe("convert", () => {
  test("between formats", () => {
    expect(convert({ markdown: "# A\n\nb **c**" }, "text")).toEqual({ text: "A\nb c" })
    const pm = convert({ markdown: "# A" }, "prosemirror") as { prosemirror: PMNode }
    expect(pm.prosemirror.content?.[0]).toEqual({
      type: "heading",
      attrs: { level: 1 },
      content: [{ type: "text", text: "A" }],
    })
    expect(convert(pm, "markdown")).toEqual({ markdown: "# A" })
  })

  test("text keeps lines and paragraphs", () => {
    const b = textBlocks("one\ntwo\n\n\nthree\r\n")
    expect(b.length).toBe(2)
    expect(b[0]?.content?.map((n) => n.type)).toEqual(["text", "hard_break", "text"])
  })

  test("bad content is the caller's mistake", () => {
    expect(() => convert({ html: "x" } as never, "text")).toThrow(InvalidContent)
    expect(() => convert({ markdown: "x" }, "html" as never)).toThrow(InvalidContent)
  })

  test("an initial state has one empty paragraph", () => {
    expect(blocksOfState(initialState([]))).toEqual([{ type: "paragraph" }])
    expect(blocksOfState(initialState(blocks("# T")))[0]?.type).toBe("heading")
  })

  test("client IDs are stable and not zero", () => {
    expect(clientIdOf("user:a")).toBe(clientIdOf("user:a"))
    expect(clientIdOf("user:a")).not.toBe(clientIdOf("user:b"))
    expect(clientIdOf("")).toBeGreaterThan(0)
  })
})

describe("edits", () => {
  const edit = (src: string, ops: EditOp[]) => {
    const { d, f } = fragmentOf(src)
    Y.transact(d, () => applyEdits(f, ops))
    return md(f)
  }

  test("replace and append", () => {
    expect(edit("# A\n\nb", [{ replace: { markdown: "c" } }])).toBe("c")
    expect(edit("# A", [{ replace: { text: "" } }])).toBe("")
    expect(edit("# A", [{ append: { markdown: "- x" } }, { append: { text: "y" } }])).toBe("# A\n\n- x\n\ny")
  })

  test("insert after a heading", () => {
    expect(edit("# A\n\nb\n\n## C\n\nd", [{ insert: { after: " c ", content: { markdown: "new" } } }])).toBe(
      "# A\n\nb\n\n## C\n\nnew\n\nd",
    )
    expect(() => edit("# A", [{ insert: { after: "Z", content: { text: "x" } } }])).toThrow(InvalidContent)
  })

  test("set a section", () => {
    const src = "# Doc\n\n## Status\n\nold\n\n### Detail\n\nmore\n\n## Next\n\nlater"
    expect(edit(src, [{ setSection: { heading: "status", content: { markdown: "new" } } }])).toBe(
      "# Doc\n\n## Status\n\nnew\n\n## Next\n\nlater",
    )
    expect(edit("# Doc", [{ setSection: { heading: "Risks", content: { text: "none" } } }])).toBe(
      "# Doc\n\n## Risks\n\nnone",
    )
    expect(() => edit("# Doc", [{ setSection: { heading: " ", content: { text: "x" } } }])).toThrow(
      InvalidContent,
    )
  })

  test("ops apply in order", () => {
    expect(
      edit("", [
        { append: { markdown: "# Title\n\nHello" } },
        { setSection: { heading: "Title", content: { markdown: "Bye" } } },
        { insert: { after: "title", content: { markdown: "First" } } },
      ]),
    ).toBe("# Title\n\nFirst\n\nBye")
  })

  test("an unknown op is refused", () => {
    expect(() => edit("x", [{ remove: 1 } as never])).toThrow(InvalidContent)
  })
})
