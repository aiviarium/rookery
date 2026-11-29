
/**
 * Where `rookery gen` writes a service's types: `"gen": { "lang": "rust", "out": "src/rookery_gen.rs" }`. One file per
 * service; a service whose types five SDKs each generate (the conformance fixture) names one here and the others
 * are generated with `--lang` and `--out`.
 */
export type AppServiceGen = { 
/**
 * `rust`, `csharp`, `python`, `kotlin` or `typescript` (`ts`).
 */
lang: string, 
/**
 * Relative to the plugin folder, without `..`: `src/rookery_gen.rs`.
 */
out: string, };
