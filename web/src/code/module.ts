// The code editor's web module, rookery.console.code: lazy, so Monaco and its services load the first time a view
// draws an editor. It offers createEditor on the client's capability bus under the key codeKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { type CodeModule, codeKey } from "./api"
import { createDiffEditor, createEditor, whenStarted } from "./editor"
import { attachLanguageServer, webSocketChannel } from "./lsp"

export default function register(host: ModuleHost): void {
  const module: CodeModule = {
    createEditor,
    createDiffEditor,
    attachLanguageServer: async (config) => {
      await whenStarted()
      return attachLanguageServer(config)
    },
    webSocketChannel,
  }
  host.provide(codeKey(host.module.facet), module)
}
