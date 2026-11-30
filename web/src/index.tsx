// Rookery's web module: the entry the hub's client loads from the rookery.console facet's web.modules.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { namespaceOf, uiFor } from "@aiviarium/sparrow-client/ui"
import { Api } from "./api"
import { registerConsole } from "./app"
import { type EditorModule, editorKey, editorModuleId } from "./editor/api"
import { hostRpc } from "./rpc"

export default function register(host: ModuleHost): void {
  // The hub's name in Sparrow (spec/ui.md 5.4), given only by the hub's own Rookery: one linked into another hub
  // through a peer prefix leaves that hub's name alone.
  let named: (() => void) | undefined
  const nameHub = host.module.facet.includes("/")
    ? undefined
    : (name: string) => {
        named?.()
        named = name ? host.provide("sparrow.hub.name", name) : undefined
      }
  const caps = {
    get: <T,>(key: string) => host.get<T>(key),
    on: <T,>(key: string, cb: (v: T | undefined) => void) => host.onCapability<T>(key, cb),
    provide: <T,>(key: string, v: T) => host.provide(key, v),
  }
  // The editor's module is lazy: loaded once, the first time a view draws a rich-text field.
  let editor: Promise<EditorModule> | undefined
  const loadEditor = () => {
    if (!editor) {
      editor = host.loadLazy(editorModuleId(host.module.id)).then(() => {
        const m = host.get<EditorModule>(editorKey(host.module.facet))
        if (!m) throw new Error("the editor module loaded but offers no editor")
        return m
      })
      // A failed load is tried again next time.
      editor.catch(() => {
        editor = undefined
      })
    }
    return editor
  }
  const stop = registerConsole(uiFor(host), new Api(hostRpc(host)), namespaceOf(host.module.facet), nameHub, caps, loadEditor)
  host.onDispose(() => {
    named?.()
    stop()
  })
}
