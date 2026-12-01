// The collab web module, rookery.console.collab: Yjs and y-prosemirror, lazy, loaded only for a field that edits a
// shared document, after the editor module, whose ProseMirror it uses (shared.ts). It offers bind and yjs on the
// capability bus under the key collabKey names.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { type CollabModule, collabKey } from "./api"
import { collabPlugins, yjs } from "./collab"

export default function register(host: ModuleHost): void {
  const module: CollabModule = { bind: (c) => ({ plugins: collabPlugins(c) }), yjs }
  host.provide(collabKey(host.module.facet), module)
}
