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
