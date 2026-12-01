// Rookery's web module: the entry the hub's client loads from the rookery.console facet's web.modules.

import type { ModuleHost } from "@aiviarium/sparrow-client"
import { namespaceOf, uiFor } from "@aiviarium/sparrow-client/ui"
import { Api } from "./api"
import { registerConsole } from "./app"
import { type CodeModule, codeKey, codeModuleId } from "./code/api"
import { type CollabModule, collabKey, collabModuleId, type EditorModule, editorKey, editorModuleId } from "./editor/api"
import { hostRpc } from "./rpc"
import { installStyle } from "./style"

export default function register(host: ModuleHost): void {
  installStyle()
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
  // The editor's modules are lazy: each loaded once, the first time a view needs it, and tried again after a failure.
  function lazy<T>(id: string, key: string, before?: () => Promise<unknown>) {
    let p: Promise<T> | undefined
    return () => {
      if (!p) {
        p = (async () => {
          await before?.()
          await host.loadLazy(id)
          const m = host.get<T>(key)
          if (!m) throw new Error(`the module ${id} loaded but offers nothing under ${key}`)
          return m
        })()
        p.catch(() => {
          p = undefined
        })
      }
      return p
    }
  }
  const loadEditor = lazy<EditorModule>(editorModuleId(host.module.id), editorKey(host.module.facet))
  // The collab module uses the editor module's ProseMirror, so the editor's loads first.
  const loadCollab = lazy<CollabModule>(collabModuleId(host.module.id), collabKey(host.module.facet), loadEditor)
  const loadCode = lazy<CodeModule>(codeModuleId(host.module.id), codeKey(host.module.facet))
  const stop = registerConsole(
    uiFor(host),
    new Api(hostRpc(host)),
    namespaceOf(host.module.facet),
    nameHub,
    caps,
    loadEditor,
    loadCollab,
    loadCode,
  )
  host.onDispose(() => {
    named?.()
    stop()
  })
}
