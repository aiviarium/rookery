// The field's look, in the kit's tokens: it reads as the kit's text area. The style goes into the document once,
// with the editor module, so the console's bundle carries none of it.

const CSS = `
.ProseMirror { position: relative; word-wrap: break-word; white-space: pre-wrap; white-space: break-spaces; font-variant-ligatures: none; font-feature-settings: "liga" 0; }
.ProseMirror pre { white-space: pre-wrap; }
.ProseMirror li { position: relative; }
.ProseMirror-hideselection *::selection { background: transparent; }
.ProseMirror-hideselection { caret-color: transparent; }
.ProseMirror [draggable][contenteditable=false] { user-select: text; }
.ProseMirror-selectednode { outline: 2px solid var(--sp-accent); }
.rk-editor { box-sizing: border-box; width: 100%; min-height: 76px; padding: 8px 10px; border: 1px solid var(--sp-line);
  border-radius: var(--sp-radius); background: var(--sp-field); color: var(--sp-text); font: inherit;
  font-size: var(--sp-fs-body); line-height: 18px; outline: none; overflow-wrap: anywhere; cursor: text; -webkit-tap-highlight-color: transparent; }
.rk-editor:hover { border-color: var(--sp-line-strong); }
.rk-editor:focus { border-color: var(--sp-accent); box-shadow: var(--sp-focus); }
.rk-editor[contenteditable=false] { cursor: default; }
.rk-editor[aria-readonly=true] { background: transparent; }
.rk-editor > * { margin: 0; }
.rk-editor[data-formatting] > * + * { margin-top: 6px; }
.rk-editor p { margin: 0; min-height: 18px; }
.rk-editor h1, .rk-editor h2, .rk-editor h3 { margin: 0; font-weight: 600; color: var(--sp-text); }
.rk-editor h1 { font-size: var(--sp-fs-title); line-height: 26px; }
.rk-editor h2 { font-size: var(--sp-fs-mark); line-height: 22px; }
.rk-editor h3 { font-size: var(--sp-fs-large); line-height: 20px; }
.rk-editor ul, .rk-editor ol { margin: 0; padding-left: 22px; }
.rk-editor li + li { margin-top: 2px; }
.rk-editor blockquote { margin: 0; padding-left: 10px; border-left: 2px solid var(--sp-line-strong); color: var(--sp-text-2); }
.rk-editor pre { margin: 0; padding: 8px 10px; border-radius: var(--sp-radius); background: var(--sp-raised); font-family: var(--sp-mono); font-size: var(--sp-fs-label); }
.rk-editor code { font-family: var(--sp-mono); font-size: var(--sp-fs-label); }
.rk-editor :not(pre) > code { padding: 1px 4px; border-radius: var(--sp-radius-xs); background: var(--sp-raised); }
.rk-editor a { color: var(--sp-accent); text-decoration: underline; text-underline-offset: 2px; }
.rk-editor hr { margin: 10px 0; border: 0; border-top: 1px solid var(--sp-line-strong); }
.rk-editor .rk-editor__empty::before { content: attr(data-placeholder); float: left; height: 0; color: var(--sp-text-4); pointer-events: none; }
.rk-callout { margin: 0; padding: 8px 10px 8px 12px; border-left: 3px solid var(--rk-tone); border-radius: var(--sp-radius);
  background: var(--rk-tone-soft); --rk-tone: var(--sp-info); --rk-tone-soft: var(--sp-info-soft); }
.rk-callout[data-callout=success] { --rk-tone: var(--sp-ok); --rk-tone-soft: var(--sp-ok-soft); }
.rk-callout[data-callout=warning] { --rk-tone: var(--sp-warn); --rk-tone-soft: var(--sp-warn-soft); }
.rk-callout[data-callout=danger] { --rk-tone: var(--sp-danger); --rk-tone-soft: var(--sp-danger-soft); }
.rk-callout > * + * { margin-top: 6px; }
.rk-tasks { list-style: none; padding-left: 0 !important; }
.rk-tasks .rk-tasks { padding-left: 26px !important; }
.rk-task { display: flex; align-items: flex-start; gap: 6px; }
.rk-task__box { flex: none; display: grid; place-items: center; width: 20px; height: 18px; cursor: pointer; user-select: none; }
.rk-task__box input { width: 14px; height: 14px; margin: 0; accent-color: var(--sp-accent); cursor: pointer; }
.rk-task__body { flex: 1; min-width: 0; }
.rk-task[data-task=done] > .rk-task__body > p { color: var(--sp-text-3); text-decoration: line-through; }
.rk-editor .tableWrapper { overflow-x: auto; max-width: 100%; margin: 8px 0; border: 1px solid var(--sp-line); border-radius: var(--sp-radius-lg); -webkit-overflow-scrolling: touch; }
.rk-editor table { width: 100%; border-collapse: collapse; table-layout: fixed; margin: 0; font-size: var(--sp-fs-small); }
.rk-editor td, .rk-editor th { position: relative; box-sizing: border-box; min-width: 80px; padding: 6px 12px; border: 0; border-bottom: 1px solid var(--sp-line);
  border-right: 1px solid var(--sp-line); vertical-align: top; text-align: left; overflow-wrap: anywhere; }
.rk-editor tr > :last-child { border-right: 0; }
.rk-editor tr:last-child > td, .rk-editor tr:last-child > th { border-bottom: 0; }
.rk-editor th { height: var(--sp-row); padding: 4px 12px; background: var(--sp-fill-faint); color: var(--sp-text-3); font-size: var(--sp-fs-caption); font-weight: 500; vertical-align: middle; }
.rk-editor td > p, .rk-editor th > p { margin: 0; }
.rk-editor td > * + *, .rk-editor th > * + * { margin-top: 4px; }
.rk-editor .selectedCell { caret-color: transparent; }
.rk-editor .selectedCell::after { content: ""; position: absolute; inset: 0; background: var(--sp-accent-soft); box-shadow: inset 0 0 0 1px var(--sp-accent); pointer-events: none; }
.rk-editor .selectedCell ::selection { background: transparent; }
.rk-editor .column-resize-handle { position: absolute; top: 0; bottom: -1px; right: -2px; z-index: 1; width: 3px; background: var(--sp-accent); pointer-events: none; }
.rk-editor.resize-cursor, .rk-editor.resize-cursor * { cursor: col-resize; }
.rk-editor .ProseMirror-gapcursor { display: none; pointer-events: none; position: absolute; }
.rk-editor .ProseMirror-gapcursor::after { content: ""; display: block; position: absolute; top: -2px; width: 20px; border-top: 1px solid var(--sp-text); animation: rk-gapcursor 1.1s steps(2, start) infinite; }
.rk-editor.ProseMirror-focused .ProseMirror-gapcursor { display: block; }
@keyframes rk-gapcursor { to { visibility: hidden; } }
.rk-image { margin: 0; }
.rk-image img { display: block; max-width: 100%; max-height: 360px; width: auto; height: auto; object-fit: contain; border-radius: var(--sp-radius); }
.rk-drag-box { position: relative; }
.rk-editor[data-drag] { padding-left: 28px; }
.rk-drag-handle { position: absolute; z-index: 1; display: grid; place-items: center; width: 20px; height: 24px; border-radius: var(--sp-radius-xs);
  color: var(--sp-text-4); font-size: var(--sp-fs-large); line-height: 1; cursor: grab; user-select: none; -webkit-user-select: none; touch-action: none; }
.rk-drag-handle[hidden] { display: none; }
.rk-drag-handle:hover { background: var(--sp-active); color: var(--sp-text-2); }
.rk-dragging, .rk-dragging * { cursor: grabbing !important; }
.rk-dragging .rk-drag-handle { color: var(--sp-accent); }
.rk-drag-line { position: absolute; z-index: 1; height: 2px; border-radius: var(--sp-radius-2xs); background: var(--sp-accent); pointer-events: none; }
.rk-drag-line[hidden] { display: none; }
.rk-collab-caret { position: relative; margin: 0 -1px; border-left: 2px solid; pointer-events: none; word-break: normal; }
.rk-collab-caret__name { position: absolute; bottom: 100%; left: -2px; padding: 0 4px; border-radius: var(--sp-radius-xs) var(--sp-radius-xs) var(--sp-radius-xs) 0; color: var(--sp-on-accent);
  font-size: var(--sp-fs-caption); font-weight: 600; line-height: 16px; white-space: nowrap; user-select: none; }
.ProseMirror-yjs-selection { background: var(--sp-selection); }
.rk-mention { padding: 0 3px; border-radius: var(--sp-radius-xs); background: var(--sp-accent-soft); color: var(--sp-accent); white-space: nowrap; }
.rk-suggest { position: fixed; z-index: 2147483002; box-sizing: border-box; width: 280px; max-height: 280px; overflow-y: auto; padding: 4px;
  border-radius: var(--sp-radius-lg); background: var(--sp-raised); box-shadow: var(--sp-shadow);
  color: var(--sp-text); font-family: var(--sp-font); font-size: var(--sp-fs-body); line-height: 18px; overscroll-behavior: contain; }
.rk-suggest[hidden] { display: none; }
.rk-suggest__item { display: flex; align-items: center; gap: 8px; min-height: 36px; padding: 4px 8px; border-radius: var(--sp-radius); cursor: pointer; }
.rk-suggest__item[aria-selected=true] { background: var(--sp-active); }
.rk-suggest__picture, .rk-suggest__glyph { flex: none; display: grid; place-items: center; width: 24px; height: 24px; overflow: hidden; border-radius: var(--sp-radius-full);
  background: var(--sp-field); color: var(--sp-text-2); font-size: var(--sp-fs-micro); font-weight: 600; }
.rk-suggest__glyph { border-radius: var(--sp-radius); font-family: var(--sp-mono); }
.rk-suggest__picture img { width: 100%; height: 100%; object-fit: cover; }
.rk-suggest__text { display: flex; flex-direction: column; min-width: 0; }
.rk-suggest__label, .rk-suggest__detail { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rk-suggest__detail { color: var(--sp-text-3); font-size: var(--sp-fs-label); }
.rk-suggest__note { padding: 8px; color: var(--sp-text-3); }
.rk-suggest__head { padding: 4px 8px 8px; color: var(--sp-text-3); font-size: var(--sp-fs-label); font-weight: 600; }
/* On a phone the list is a sheet on top of the keyboard, with rows a finger can hit. */
.rk-suggest--sheet { left: 0; right: 0; width: auto; max-height: 45vh; padding: 8px 8px calc(8px + env(safe-area-inset-bottom));
  border-radius: var(--sp-radius-2xl) var(--sp-radius-2xl) 0 0; font-size: var(--sp-fs-mark); line-height: 22px; }
.rk-suggest--sheet::before { content: ""; display: block; width: 36px; height: 4px; margin: 0 auto 8px; border-radius: var(--sp-radius-2xs); background: var(--sp-line-strong); }
.rk-suggest--sheet .rk-suggest__item { min-height: 48px; padding: 6px 10px; }
.rk-suggest--sheet .rk-suggest__picture, .rk-suggest--sheet .rk-suggest__glyph { width: 32px; height: 32px; font-size: var(--sp-fs-label); }
/* A phone: text at 16px, so focusing the field doesn't zoom the page, and the field is a proper touch target. */
@media (pointer: coarse) {
  .rk-editor { min-height: 88px; font-size: var(--sp-fs-mark); line-height: 22px; padding: 10px 12px; }
  .rk-editor p { min-height: 22px; }
  .rk-editor[data-drag] { padding-left: 34px; }
  .rk-drag-handle { width: 28px; height: 44px; font-size: var(--sp-fs-figure); }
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
