// The field's look, in the kit's tokens: it reads as the kit's text area. The style goes into the document once,
// with the editor module, so the console's bundle carries none of it.

const CSS = `
.ProseMirror { position: relative; word-wrap: break-word; white-space: pre-wrap; white-space: break-spaces; font-variant-ligatures: none; font-feature-settings: "liga" 0; }
.ProseMirror pre { white-space: pre-wrap; }
.ProseMirror li { position: relative; }
.ProseMirror-hideselection *::selection { background: transparent; }
.ProseMirror-hideselection { caret-color: transparent; }
.ProseMirror [draggable][contenteditable=false] { user-select: text; }
.ProseMirror-selectednode { outline: 2px solid var(--sp-accent, #b5d94c); }
.rk-editor { box-sizing: border-box; width: 100%; min-height: 76px; padding: 8px 10px; border: 1px solid var(--sp-line, rgba(255,255,255,.08));
  border-radius: var(--sp-radius, 6px); background: var(--sp-field, #141414); color: var(--sp-text, #ededed); font: inherit;
  font-size: 13px; line-height: 18px; outline: none; overflow-wrap: anywhere; cursor: text; -webkit-tap-highlight-color: transparent; }
.rk-editor:hover { border-color: var(--sp-line-strong, rgba(255,255,255,.14)); }
.rk-editor:focus { border-color: var(--sp-accent, #b5d94c); box-shadow: var(--sp-focus, none); }
.rk-editor[contenteditable=false] { cursor: default; }
.rk-editor[aria-readonly=true] { background: transparent; }
.rk-editor > * { margin: 0; }
.rk-editor[data-formatting] > * + * { margin-top: 6px; }
.rk-editor p { margin: 0; min-height: 18px; }
.rk-editor h1, .rk-editor h2, .rk-editor h3 { margin: 0; font-weight: 600; color: var(--sp-text, #ededed); }
.rk-editor h1 { font-size: 20px; line-height: 26px; }
.rk-editor h2 { font-size: 16px; line-height: 22px; }
.rk-editor h3 { font-size: 14px; line-height: 20px; }
.rk-editor ul, .rk-editor ol { margin: 0; padding-left: 22px; }
.rk-editor li + li { margin-top: 2px; }
.rk-editor blockquote { margin: 0; padding-left: 10px; border-left: 2px solid var(--sp-line-strong, rgba(255,255,255,.14)); color: var(--sp-text-2, #a8a8a8); }
.rk-editor pre { margin: 0; padding: 8px 10px; border-radius: var(--sp-radius, 6px); background: var(--sp-raised, #171717); font-family: var(--sp-mono, monospace); font-size: 12px; }
.rk-editor code { font-family: var(--sp-mono, monospace); font-size: 0.92em; }
.rk-editor :not(pre) > code { padding: 1px 4px; border-radius: 4px; background: var(--sp-raised, #171717); }
.rk-editor a { color: var(--sp-accent, #b5d94c); text-decoration: underline; text-underline-offset: 2px; }
.rk-editor hr { margin: 10px 0; border: 0; border-top: 1px solid var(--sp-line-strong, rgba(255,255,255,.14)); }
.rk-editor .rk-editor__empty::before { content: attr(data-placeholder); float: left; height: 0; color: var(--sp-text-4, #555); pointer-events: none; }
.rk-callout { margin: 0; padding: 8px 10px 8px 12px; border-left: 3px solid var(--rk-tone); border-radius: var(--sp-radius, 6px);
  background: color-mix(in srgb, var(--rk-tone) 10%, transparent); --rk-tone: var(--sp-info, #6aa8ff); }
.rk-callout[data-callout=success] { --rk-tone: var(--sp-ok, #5fcf80); }
.rk-callout[data-callout=warning] { --rk-tone: var(--sp-warn, #e8b54a); }
.rk-callout[data-callout=danger] { --rk-tone: var(--sp-danger, #ef6a6a); }
.rk-callout > * + * { margin-top: 6px; }
.rk-tasks { list-style: none; padding-left: 0 !important; }
.rk-tasks .rk-tasks { padding-left: 26px !important; }
.rk-task { display: flex; align-items: flex-start; gap: 6px; }
.rk-task__box { flex: none; display: grid; place-items: center; width: 20px; height: 18px; cursor: pointer; user-select: none; }
.rk-task__box input { width: 14px; height: 14px; margin: 0; accent-color: var(--sp-accent, #b5d94c); cursor: pointer; }
.rk-task__body { flex: 1; min-width: 0; }
.rk-task[data-task=done] > .rk-task__body > p { color: var(--sp-text-3, #7a7a7a); text-decoration: line-through; }
.rk-editor .tableWrapper { overflow-x: auto; max-width: 100%; -webkit-overflow-scrolling: touch; }
.rk-editor table { border-collapse: collapse; table-layout: fixed; min-width: 100%; }
.rk-editor td, .rk-editor th { position: relative; min-width: 80px; padding: 4px 8px; border: 1px solid var(--sp-line-strong, rgba(255,255,255,.14)); vertical-align: top; text-align: left; }
.rk-editor th { background: var(--sp-raised, #171717); font-weight: 600; }
.rk-editor td > * + *, .rk-editor th > * + * { margin-top: 4px; }
.rk-editor .selectedCell::after { content: ""; position: absolute; inset: 0; background: var(--sp-accent-soft, rgba(181,217,76,.12)); pointer-events: none; }
.rk-editor .column-resize-handle { display: none; }
.rk-image { margin: 0; }
.rk-image img { display: block; max-width: 100%; max-height: 360px; width: auto; height: auto; object-fit: contain; border-radius: var(--sp-radius, 6px); }
.rk-drag-box { position: relative; }
.rk-editor[data-drag] { padding-left: 28px; }
.rk-drag-handle { position: absolute; z-index: 1; display: grid; place-items: center; width: 20px; height: 24px; border-radius: 4px;
  color: var(--sp-text-4, #555); font-size: 14px; line-height: 1; cursor: grab; user-select: none; -webkit-user-select: none; touch-action: none; }
.rk-drag-handle[hidden] { display: none; }
.rk-drag-handle:hover { background: var(--sp-active, rgba(255,255,255,.07)); color: var(--sp-text-2, #a8a8a8); }
.rk-dragging, .rk-dragging * { cursor: grabbing !important; }
.rk-dragging .rk-drag-handle { color: var(--sp-accent, #b5d94c); }
.rk-drag-line { position: absolute; z-index: 1; height: 2px; border-radius: 1px; background: var(--sp-accent, #b5d94c); pointer-events: none; }
.rk-drag-line[hidden] { display: none; }
.rk-collab-caret { position: relative; margin: 0 -1px; border-left: 2px solid; pointer-events: none; word-break: normal; }
.rk-collab-caret__name { position: absolute; bottom: 100%; left: -2px; padding: 0 4px; border-radius: 4px 4px 4px 0; color: #111;
  font-size: 11px; font-weight: 600; line-height: 16px; white-space: nowrap; user-select: none; }
.ProseMirror-yjs-selection { background: rgba(181,217,76,.18); }
.rk-mention { padding: 0 3px; border-radius: 4px; background: var(--sp-accent-soft, rgba(181,217,76,.12)); color: var(--sp-accent, #b5d94c); white-space: nowrap; }
.rk-suggest { position: fixed; z-index: 2147483002; box-sizing: border-box; width: 280px; max-height: 280px; overflow-y: auto; padding: 4px;
  border-radius: var(--sp-radius-lg, 10px); background: var(--sp-raised, #171717); box-shadow: var(--sp-shadow, 0 12px 32px rgba(0,0,0,.5));
  color: var(--sp-text, #ededed); font: 13px/18px var(--sp-font, system-ui, sans-serif); overscroll-behavior: contain; }
.rk-suggest[hidden] { display: none; }
.rk-suggest__item { display: flex; align-items: center; gap: 8px; min-height: 36px; padding: 4px 8px; border-radius: var(--sp-radius, 6px); cursor: pointer; }
.rk-suggest__item[aria-selected=true] { background: var(--sp-active, rgba(255,255,255,.07)); }
.rk-suggest__picture, .rk-suggest__glyph { flex: none; display: grid; place-items: center; width: 24px; height: 24px; overflow: hidden; border-radius: 999px;
  background: var(--sp-field, #141414); color: var(--sp-text-2, #a8a8a8); font-size: 10px; font-weight: 600; }
.rk-suggest__glyph { border-radius: var(--sp-radius, 6px); font-family: var(--sp-mono, monospace); }
.rk-suggest__picture img { width: 100%; height: 100%; object-fit: cover; }
.rk-suggest__text { display: flex; flex-direction: column; min-width: 0; }
.rk-suggest__label, .rk-suggest__detail { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rk-suggest__detail { color: var(--sp-text-3, #7a7a7a); font-size: 12px; }
.rk-suggest__note { padding: 8px; color: var(--sp-text-3, #7a7a7a); }
.rk-suggest__head { padding: 4px 8px 8px; color: var(--sp-text-3, #7a7a7a); font-size: 12px; font-weight: 600; }
/* On a phone the list is a sheet on top of the keyboard, with rows a finger can hit. */
.rk-suggest--sheet { left: 0; right: 0; width: auto; max-height: 45vh; padding: 8px 8px calc(8px + env(safe-area-inset-bottom));
  border-radius: 14px 14px 0 0; font-size: 16px; line-height: 22px; }
.rk-suggest--sheet::before { content: ""; display: block; width: 36px; height: 4px; margin: 0 auto 8px; border-radius: 2px; background: var(--sp-line-strong, rgba(255,255,255,.14)); }
.rk-suggest--sheet .rk-suggest__item { min-height: 48px; padding: 6px 10px; }
.rk-suggest--sheet .rk-suggest__picture, .rk-suggest--sheet .rk-suggest__glyph { width: 32px; height: 32px; font-size: 12px; }
/* A phone: text at 16px, so focusing the field doesn't zoom the page, and the field is a proper touch target. */
@media (pointer: coarse) {
  .rk-editor { min-height: 88px; font-size: 16px; line-height: 22px; padding: 10px 12px; }
  .rk-editor p { min-height: 22px; }
  .rk-editor[data-drag] { padding-left: 34px; }
  .rk-drag-handle { width: 28px; height: 44px; font-size: 18px; }
  /* A to-do's box is a 44px target, centred on the first line. */
  .rk-task__box { width: 28px; height: 22px; margin: -11px -4px -11px -6px; padding: 11px 4px 11px 6px; box-sizing: content-box; }
  .rk-task__box input { width: 18px; height: 18px; }
}
`

const installed = new WeakSet<Document>()

export function installStyle(doc: Document): void {
  if (installed.has(doc)) return
  installed.add(doc)
  const el = doc.createElement("style")
  el.dataset.rookeryEditor = ""
  el.textContent = CSS
  doc.head.append(el)
}
