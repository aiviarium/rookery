// What the console knows of the editor module without loading it: its id, its capability key, and the types of
// what it offers. Only types cross over, so the console's bundle stays free of ProseMirror.

import type { yjs } from "./collab"
import type { createField } from "./field"

export type { ImageChoice, ImageSource } from "./blocks"
export type { Collab } from "./collab"
export type { Features, Field, FieldOptions } from "./field"
export type { Mentionable, MentionSource } from "./mentions"

/** What the editor module provides. */
export interface EditorModule {
  createField: typeof createField
  /** Yjs and its awareness, for making the shared documents a field's collab option takes. */
  yjs: typeof yjs
}

/** The editor module's id, next to the console module's (rookery.console.web → rookery.console.editor). */
export const editorModuleId = (consoleModuleId: string) => consoleModuleId.replace(/\.web$/, ".editor")

/** The capability key the editor module provides under, for its facet (with any peer prefix). */
export const editorKey = (facet: string) => `${facet}.editor`
