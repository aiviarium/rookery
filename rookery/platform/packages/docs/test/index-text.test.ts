import { describe, expect, test } from "bun:test"
import { indexOf, normalise, normaliseContent, plainText } from "../src"
import { contentOf, nodeType, type PMNode } from "../src/index-text"
import { schema } from "../src/schema"

const docOf = (content: PMNode[]) => schema.nodeFromJSON({ type: "doc", content })

describe("normalising", () => {
  test("wraps and repairs content from outside", () => {
    const got =
      normaliseContent([
        { type: "text", text: "loose" },
        { type: "mystery", content: [{ type: "text", text: "kept" }] },
        { type: "bullet_list", content: [{ type: "paragraph", content: [{ type: "text", text: "a" }] }] },
        { type: "blockquote" },
      ]).content ?? []
    expect(nodeType(got[0])).toBe("paragraph")
    expect(got[1]?.content?.[0]?.text).toBe("kept")
    expect(got[2]?.content?.[0]?.type).toBe("list_item")
    expect(got[3]?.content?.[0]?.type).toBe("paragraph")
  })

  test("keeps a toggle's first line a paragraph", () => {
    const got =
      normaliseContent([{ type: "toggle", content: [{ type: "heading", attrs: { level: 2 } }] }]).content ??
      []
    expect(got[0]).toEqual({
      type: "toggle",
      attrs: { open: false },
      content: [{ type: "paragraph" }, { type: "heading", attrs: { level: 2 } }],
    })
  })

  test("a document round-trips its JSON", () => {
    const json: PMNode = {
      type: "doc",
      content: [
        { type: "heading", attrs: { level: 2 }, content: [{ type: "text", text: "Plan" }] },
        {
          type: "table",
          content: [
            {
              type: "table_row",
              content: [
                { type: "table_cell", content: [{ type: "text", text: "loose" }] },
                { type: "table_cell" },
              ],
            },
          ],
        },
      ],
    }
    const out = normalise(schema.nodeFromJSON(json)).toJSON() as PMNode
    expect(out.content?.[0]?.attrs?.level).toBe(2)
    expect(out.content?.[1]?.content?.[0]?.content?.[0]?.content?.[0]?.content?.[0]?.text).toBe("loose")
    expect(out.content?.[1]?.content?.[0]?.content?.[1]?.content?.[0]?.type).toBe("paragraph")
  })
})

describe("plain text and index", () => {
  test("text, title, mentions and blobs", () => {
    const doc = docOf([
      { type: "paragraph" },
      { type: "heading", attrs: { level: 1 }, content: [{ type: "text", text: "  Launch plan " }] },
      {
        type: "paragraph",
        content: [
          { type: "mention", attrs: { uri: "user://a", label: "@ada" } },
          { type: "mention", attrs: { uri: "user://a", label: "@ada" } },
        ],
      },
      { type: "image", attrs: { src: "/blobs/b1", blob: "blob://b1", alt: "chart" } },
      { type: "plugin_block", attrs: { type: "probe.counter", attrs: { label: "Visits", count: 3 } } },
      { type: "file", attrs: { src: "/blobs/f1", blob: "blob://f1", name: "notes.txt" } },
    ])
    expect(plainText(doc)).toBe("Launch plan \n@ada@ada\nchart\nnotes.txt")
    const ix = indexOf(doc)
    expect(ix.title).toBe("Launch plan")
    expect(ix.text).toBe("Launch plan \n@ada@ada\nchart\nnotes.txt")
    expect(ix.mentions).toEqual(["user://a"])
    expect(ix.blobs).toEqual(["blob://b1", "blob://f1"])
  })

  test("the title is the first non-empty line, at most 120 characters", () => {
    const doc = docOf([
      { type: "paragraph" },
      { type: "paragraph", content: [{ type: "text", text: `  ${"x".repeat(200)}` }] },
    ])
    expect(indexOf(doc).title).toBe("x".repeat(120))
  })

  test("a document with no text has no title", () => {
    expect(indexOf(docOf([{ type: "paragraph" }])).title).toBe("")
  })

  test("normalise wraps loose inline content", () => {
    const doc = schema.nodeFromJSON(
      normaliseContent([
        { type: "paragraph", content: [{ type: "mystery", content: [{ type: "text", text: "x" }] }] },
      ]),
    )
    expect(contentOf(normalise(doc).toJSON() as PMNode)[0]?.content?.[0]?.text).toBe("x")
  })
})
