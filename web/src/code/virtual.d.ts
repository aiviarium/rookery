// Modules the bundle build makes up (web/tools/code.ts).

/** A worker, built to one file and embedded as its source text. */
declare module "rk-worker:*" {
  const source: string
  export default source
}

/** The TextMate tokenizer's WebAssembly: where to fetch it from. */
declare module "rk-wasm:onig" {
  export default function onigUrl(): string
}
