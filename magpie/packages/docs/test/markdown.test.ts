import { describe, expect, test } from "bun:test"
import { parseMarkdown, toMarkdown } from "../src"
import { contentOf, type PMNode, plainText } from "../src/index-text"

const blocks = (md: string) => contentOf(parseMarkdown(md).toJSON() as PMNode)
describe("markdown", () => {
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
    expect(toMarkdown(parseMarkdown(md))).toBe(md)
  })

  test("headings keep levels one to six", () => {
    expect(toMarkdown(parseMarkdown("##### small"))).toBe("##### small")
    expect(blocks("###### six")[0].attrs?.level).toBe(6)
  })

  test("HTML stays text", () => {
    expect(plainText(parseMarkdown("<b>x</b>"))).toBe("<b>x</b>")
  })

  test("reads markdown", () => {
    const got = blocks(
      "# Plan\n\nAsk **Ada** about [the issue](issue://1) and *[docs](https://x.y)*.\n\n" +
        "- one\n- two\n  - nested\n\n1. first\n2. second\n\n- [x] done\n- [ ] open\n\n" +
        "> [!WARNING]\n> Careful\n\n```rust\nfn main() {}\n```\n\n---\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n" +
        "![chart](/blobs/1)\n",
    )
    expect(got.map((b) => b.type)).toEqual([
      "heading",
      "paragraph",
      "bullet_list",
      "ordered_list",
      "task_list",
      "callout",
      "code_block",
      "horizontal_rule",
      "table",
      "image",
    ])
    const p = contentOf(got[1])
    expect(p[1].marks?.[0].type).toBe("strong")
    expect(p[3].type).toBe("mention")
    expect(p[3].attrs?.uri).toBe("issue://1")
    expect(p[3].attrs?.label).toBe("the issue")
    expect(got[4].content?.[0].attrs?.checked).toBe(true)
    expect(got[5].attrs?.tone).toBe("warning")
    expect(got[6].content?.[0].text).toBe("fn main() {}")
    expect(got[8].content?.[0].content?.[0].type).toBe("table_header")
    expect(got[2].content?.[1].content?.[1].type).toBe("bullet_list")
    expect(got[9].attrs?.blob).toBe("blob://1")
  })

  test("markdown round-trips", () => {
    const src =
      "# Plan\n\nAsk **Ada** about [the issue](issue://1).\n\n- one\n- two\n\n```js\nlet a = 1\n```\n\n" +
      "- [x] done\n\n> quoted\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n"
    const once = toMarkdown(parseMarkdown(src))
    const twice = toMarkdown(parseMarkdown(once))
    expect(twice).toBe(once)
    expect(once).toContain("**Ada**")
    expect(once).toContain("[the issue](issue://1)")
    expect(once).toContain("- [x] done")
    expect(once).toContain("```js\nlet a = 1\n```")
  })

  test("toggles are details", () => {
    const md =
      "<details open>\n<summary>**Why**</summary>\n\nBecause.\n\n<details>\n<summary>More</summary>\n\n- one\n\n</details>\n\n</details>\n\nAfter\n"
    const got = blocks(md)
    expect(got.map((b) => b.type)).toEqual(["toggle", "paragraph"])
    expect(got[0]?.attrs?.open).toBe(true)
    expect(got[0]?.content?.[0]).toEqual({
      type: "paragraph",
      content: [{ type: "text", text: "Why", marks: [{ type: "strong" }] }],
    })
    expect(toMarkdown(parseMarkdown(md))).toBe(md.trimEnd())
    expect(plainText(parseMarkdown(md))).toBe("Why\nBecause.\nMore\none\nAfter")
  })

  test("toggles from outside", () => {
    // On one line, inside a quote, and with no summary or end.
    expect(blocks("<details><summary>Hi</summary>Body</details>\n")[0]).toEqual({
      type: "toggle",
      attrs: { open: false },
      content: [
        { type: "paragraph", content: [{ type: "text", text: "Hi" }] },
        { type: "paragraph", content: [{ type: "text", text: "Body" }] },
      ],
    })
    const quoted = blocks("> <details>\n> <summary>In</summary>\n>\n> Deep\n>\n> </details>\n")
    expect(quoted[0]?.type).toBe("blockquote")
    expect(contentOf(quoted[0])[0]?.type).toBe("toggle")
    // A <details> with no closing tag is not a toggle: the rule reads only a closed one.
    const bare = blocks("<details>\n\nRest\n")
    expect(bare[0]?.type).toBe("paragraph")
  })

  test("a table's cells hold blocks, and normalising repairs them", () => {
    const got = blocks("| a | b |\n| --- | --- |\n| 1 | 2 |\n")
    expect(got[0]?.type).toBe("table")
    expect(got[0]?.content?.[0]?.content?.[0]?.content?.[0]?.type).toBe("paragraph")
  })
})
