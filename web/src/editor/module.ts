// The editor's web module, rookery.console.editor: lazy, so ProseMirror and Markdown load the first time a view
// draws a field. It offers createField on the client's capability bus under the key editorKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { editorKey } from "./api"
import { createField } from "./field"

export default function register(host: ModuleHost): void {
  host.provide(editorKey(host.module.facet), { createField })
}
