// What the console knows of the editor module without loading it: its id, its capability key, and the types of
// what it offers. Only types cross over, so the console's bundle stays free of ProseMirror and Yjs.

import type { Collab, yjs } from "./collab"
import type { CollabBinding, createField } from "./field"

export type { ImageChoice, ImageSource } from "./blocks"
export type { Collab } from "./collab"
export type { CollabBinding, Features, Field, FieldOptions } from "./field"
export type { Mentionable, MentionSource } from "./mentions"
export type { FieldMenuItem } from "./menu"

/** What the editor module provides. */
export interface EditorModule {
  createField: typeof createField
}

/** What the collab module provides: a field's binding to a shared document, and the Yjs to make documents with. */
export interface CollabModule {
  /** The binding a field's collab option takes. */
  bind(c: Collab): CollabBinding
  /** Yjs and its awareness: documents and providers must use this copy, the one the binding uses. */
  yjs: typeof yjs
}

/** The editor module's id, next to the console module's (rookery.console.web → rookery.console.editor). */
export const editorModuleId = (consoleModuleId: string) => consoleModuleId.replace(/\.web$/, ".editor")

/** The collab module's id (rookery.console.web → rookery.console.collab). */
export const collabModuleId = (consoleModuleId: string) => consoleModuleId.replace(/\.web$/, ".collab")

/** The capability key the collab module provides under. */
export const collabKey = (facet: string) => `${facet}.collab`

/** The capability key the editor module provides under, for its facet (with any peer prefix). */
export const editorKey = (facet: string) => `${facet}.editor`
