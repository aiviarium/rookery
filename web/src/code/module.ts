// The code editor's web module, rookery.console.code: lazy, so Monaco and its services load the first time a view
// draws an editor. It offers createEditor on the client's capability bus under the key codeKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { type CodeModule, codeKey } from "./api"
import { createEditor } from "./editor"

export default function register(host: ModuleHost): void {
  const module: CodeModule = { createEditor }
  host.provide(codeKey(host.module.facet), module)
}
