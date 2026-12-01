// The editor's web module, rookery.console.editor: lazy, so ProseMirror and Markdown load the first time a view
// draws a field. It offers createField on the client's
// capability bus under the key editorKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { type EditorModule, editorKey } from "./api"
import { createField } from "./field"
import { shareProsemirror } from "./shared"

// Before the collab module can load: it uses this module's ProseMirror.
shareProsemirror()

export default function register(host: ModuleHost): void {
  const module: EditorModule = { createField }
  host.provide(editorKey(host.module.facet), module)
}
