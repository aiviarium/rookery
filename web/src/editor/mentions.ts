// @mentions: "@" at the start of a word opens a picker of people (or other entities) from the field's source, and
// picking one puts a mention node in the text, followed by a space. Backspace after a mention removes it whole.

import type { Schema } from "prosemirror-model"
import { type Plugin, TextSelection } from "prosemirror-state"
import { type SuggestItem, suggest } from "./suggest"

/** Someone a field may mention. */
export interface Mentionable {
  /** The entity's URI, such as user://<hex id>. */
  uri: string
  /** The name the mention shows. */
  label: string
  /** A second line, such as @handle. */
  detail?: string
  /** Their picture's URL, loaded when shown. */
  picture?: () => Promise<string | undefined>
}

/** Where a field finds who it may mention. */
export interface MentionSource {
  search(query: string): Promise<Mentionable[]>
  /** The list's accessible name; "People" by default. */
  name?: string
  /** Shown when the query is empty and the source lists no one for it. */
  hint?: string
}

type Item = SuggestItem & { mention: Mentionable }

/** The mention picker for a schema with mentions. */
export function mentions(schema: Schema, source: MentionSource): Plugin {
  const type = schema.nodes.mention!
  return suggest<Item>({
    char: "@",
    name: source.name ?? "People",
    async items(query) {
      const found = await source.search(query)
      return found.map((m) => ({
        key: m.uri,
        label: m.label,
        detail: m.detail,
        picture: m.picture ?? (() => Promise.resolve(undefined)),
        mention: m,
      }))
    },
    empty: (q) => (q ? `No one matches “${q}”` : (source.hint ?? "Type a name")),
    pick(view, item, range) {
      const node = type.create({ uri: item.mention.uri, label: item.mention.label })
      const tr = view.state.tr.replaceWith(range.from, range.to, [node, schema.text(" ")])
      tr.setSelection(TextSelection.create(tr.doc, range.from + 2))
      view.dispatch(tr.scrollIntoView())
    },
  })
}
