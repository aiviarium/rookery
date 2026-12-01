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
