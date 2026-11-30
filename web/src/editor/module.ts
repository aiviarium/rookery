// The editor's web module, rookery.console.editor: lazy, so ProseMirror and Markdown load the first time a view
// draws a field. It offers createField, and the Yjs a shared field needs, on the client's capability bus under the key editorKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { type EditorModule, editorKey } from "./api"
import { yjs } from "./collab"
import { createField } from "./field"

export default function register(host: ModuleHost): void {
  const module: EditorModule = { createField, yjs }
  host.provide(editorKey(host.module.facet), module)
}
