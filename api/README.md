# @rookery/api

The types and method descriptors of every interface Rookery publishes, for clients that call them over Sparrow.
`src/index.ts` is generated from `interfaces/` (`go run ./cmd/gen` there); don't edit it.

Rookery has no UI of its own. Crow's Rookery integration draws the console and vendors this package as a tarball:
`bun run rookery-update` in Crow packs it from a Rookery checkout.
