// The console's own layout classes (rk-*), in the page's app layer above the kit's components. Colours, radii and
// type come from Sparrow's --sp-* tokens; the token lint checks this file with the rest of src.

const css = `
@layer app {
  .rk-fill { flex: 1; min-height: 0; }
  .rk-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .rk-row--tight { gap: 6px; }
  .rk-row--loose { gap: 16px; }
  .rk-row--snug { gap: 4px; }
  .rk-row--top { align-items: flex-start; }
  .rk-row--end { justify-content: flex-end; }
  .rk-row--center { justify-content: center; }
  .rk-stack { display: flex; flex-direction: column; gap: 8px; }
  .rk-stack--tight { gap: 4px; }
  .rk-stack--snug { gap: 6px; }
  .rk-stack--loose { gap: 12px; }
  .rk-grow { flex: 1; min-width: 0; }
  .rk-nowrap { white-space: nowrap; }
  .rk-strong { font-weight: 600; }
  .rk-plain { font-weight: 400; }
  .rk-pad { padding: 8px; }
  .rk-list { margin: 0; padding-left: 18px; display: flex; flex-direction: column; gap: 4px; }
  .rk-summary { cursor: pointer; }
  .rk-full { width: 100%; height: 100%; }
  .rk-indent { padding-left: calc(var(--rk-depth, 0) * 18px); }
  [hidden].rk-stack, [hidden].rk-full { display: none; }
  .rk-picture { width: 64px; height: 64px; border-radius: var(--sp-radius-full); object-fit: cover; }
  .rk-picture--none { border: 1px dashed currentColor; }
  .rk-term {
    flex: 1; min-height: 320px; padding: 8px; overflow: auto; outline: none; white-space: pre;
    background: var(--sp-field); color: var(--sp-text); border-radius: var(--sp-radius);
    font-size: var(--sp-fs-large); line-height: 17px;
  }
  .rk-term__cursor { background: var(--sp-text); color: var(--sp-bg); }
  .rk-desk { display: flex; flex: 1; min-height: 0; }
  .rk-desk__stage {
    position: relative; flex: 1; min-width: 0; overflow: hidden;
    border-radius: var(--sp-radius-lg); background: var(--sp-raised);
  }
  .rk-desk__notice { position: absolute; top: 12px; left: 12px; right: 12px; z-index: 1; }
  .rk-desk__tab { height: min(72vh, 900px); min-height: 320px; border-radius: var(--sp-radius); overflow: hidden; }
  .rk-desk__tab[hidden] { display: none; }
  .rk-desk__full { flex: 1; min-height: calc(100vh - 140px); border-radius: var(--sp-radius); overflow: hidden; }
  .rk-code { position: relative; display: flex; flex-direction: column; flex: 1; min-height: 240px; }
  .rk-code > .sp-context { flex: 1; min-height: 0; display: flex; flex-direction: column; border-radius: 0; }
  .rk-code__mount { flex: 1; min-width: 0; min-height: 240px; overflow: hidden; border: 1px solid var(--sp-line); border-radius: var(--sp-radius); }
  .rk-files { position: relative; display: flex; flex-direction: column; gap: 8px; min-width: 0; }
  .rk-files__bar { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .rk-files__name { display: inline-flex; align-items: center; gap: 8px; min-width: 0; }
  .rk-files__name .sp-icon { color: var(--sp-text-3); flex: none; }
  .rk-files__label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .rk-files__target { color: var(--sp-text-3); font-family: var(--sp-mono); font-size: var(--sp-fs-small); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .rk-files__mode { color: var(--sp-text-3); font-family: var(--sp-mono); font-size: var(--sp-fs-small); }
  .rk-files tbody tr[data-key]:focus { outline: none; background: var(--sp-active); }
  .sp-main__inner:has(.rk-file-view) { max-width: none; display: flex; flex-direction: column; min-height: 100%; padding-block: 16px; }
  .sp-main__inner:has(.rk-file-view) > .sp-view-stack { flex: 1; min-height: 0; }
  .rk-file-view { flex: 1; display: flex; flex-direction: column; min-height: calc(100vh - 100px); }
  .rk-files__heading { margin-bottom: 4px; color: var(--sp-text-3); font-size: var(--sp-fs-caption); }
  .rk-files__where-btn { max-width: 220px; gap: 6px; }
  @media (max-width: 720px) { .rk-files__where-btn .rk-files__label { display: none; } }
  .rk-files__view { display: flex; flex-direction: column; gap: 10px; padding: 4px 2px; min-width: 180px; }
  .rk-files__where { display: flex; flex-direction: column; gap: 2px; min-width: 340px; max-width: min(480px, 80vw); }
  .rk-files__root { display: flex; align-items: center; gap: 8px; width: 100%; min-height: var(--sp-row); padding: 0 8px; border: 0; border-radius: var(--sp-radius-sm); background: transparent; color: var(--sp-text); font: inherit; text-align: start; cursor: pointer; }
  .rk-files__root:hover { background: var(--sp-hover); }
  .rk-files__root[data-current] { background: var(--sp-active); }
  .rk-files__root .rk-files__label { flex: none; }
  .rk-files__root .rk-files__target { margin-inline-start: auto; }
  .rk-files__acts { margin-top: 6px; padding: 8px 8px 2px; border-top: 1px solid var(--sp-line); }
  .rk-files__drop { position: absolute; inset: 0; z-index: 2; display: flex; align-items: center; justify-content: center; gap: 8px; border: 2px dashed var(--sp-accent); border-radius: var(--sp-radius-lg); background: color-mix(in srgb, var(--sp-bg) 80%, transparent); color: var(--sp-accent-text); pointer-events: none; }
  .rk-path { flex: 1; min-width: 0; height: var(--sp-control); display: flex; align-items: center; border: 1px solid var(--sp-line); border-radius: var(--sp-radius); background: var(--sp-field); }
  .rk-path[data-editing] { border-color: var(--sp-accent); box-shadow: var(--sp-focus); }
  .rk-path[data-bad] { border-color: var(--sp-danger); }
  .rk-path__segs { flex: 1; min-width: 0; height: 100%; overflow-x: auto; scrollbar-width: none; cursor: text; display: flex; align-items: center; }
  .rk-path__segs::-webkit-scrollbar { display: none; }
  .rk-path__trail { display: flex; align-items: center; gap: 0; padding: 0 4px; white-space: nowrap; }
  .rk-path__trail .sp-icon { color: var(--sp-text-4); flex: none; }
  .rk-path__seg { border: 0; background: transparent; color: var(--sp-text-2); font: inherit; font-family: var(--sp-mono); font-size: var(--sp-fs-small); padding: 2px 6px; border-radius: var(--sp-radius-xs); cursor: pointer; }
  .rk-path__seg:hover { background: var(--sp-hover); color: var(--sp-text); }
  .rk-path__seg[data-here] { color: var(--sp-text); }
  .rk-path__input { flex: 1; min-width: 0; height: 100%; border: 0; outline: 0; background: transparent; color: var(--sp-text); font-family: var(--sp-mono); font-size: var(--sp-fs-small); padding: 0 10px; }
  .rk-file__other { display: flex; align-items: center; justify-content: center; flex: 1; min-height: 240px; overflow: auto; }
  .rk-file__image { max-width: 100%; max-height: 100%; object-fit: contain; border-radius: var(--sp-radius); }
  .rk-filepanel { display: flex; flex-direction: column; height: 100%; min-height: 0; gap: 6px; }
  .rk-filepanel__head { display: flex; align-items: center; gap: 8px; flex: none; }
  .rk-filepanel__body { display: flex; flex-direction: column; flex: 1; min-height: 0; border: 1px solid var(--sp-line); border-radius: var(--sp-radius); overflow: hidden; }
  .rk-file { display: flex; flex-direction: column; gap: 8px; flex: 1; min-height: 0; height: 100%; }
  .rk-file__bar { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; flex: none; }
  .rk-file__body { display: flex; flex-direction: column; flex: 1; min-height: 0; border: 1px solid var(--sp-line); border-radius: var(--sp-radius); overflow: hidden; background: var(--sp-surface); }
  .rk-code[data-bare] { min-height: 0; flex: 1; }
  .rk-code[data-bare] .rk-code__mount { border: 0; border-radius: 0; min-height: 0; }
  .rk-code[data-fit] { flex: none; min-height: 0; }
  .rk-code[data-fit] .rk-code__mount { flex: none; min-height: 0; }
  .rk-code:not([data-code="ready"]) .rk-code__mount { position: absolute; inset: 0; visibility: hidden; }
}
`

let installed = false

/** Adds the console's stylesheet to the page, once. */
export function installStyle(doc: Document = document): void {
  if (installed || doc.getElementById("rookery-console-style")) return
  installed = true
  const el = doc.createElement("style")
  el.id = "rookery-console-style"
  el.textContent = css
  doc.head.appendChild(el)
}
