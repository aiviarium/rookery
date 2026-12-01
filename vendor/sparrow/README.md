# vendor/sparrow

Sparrow's JavaScript packages, packed from a Sparrow commit (`SOURCE` says which):

- `@aiviarium/sparrow`: the protocol (the SDK and the extension host use it)
- `@aiviarium/sparrow-client`: the Web Profile client and the hull
- `@aiviarium/sparrow-ui`: the UI kit; pages serve it to modules as `@aiviarium/sparrow-client/ui`

The SDK, `host/` and `web/` install these tarballs, so nothing in Rookery reads a Sparrow checkout. To move to a
newer Sparrow, run `make sparrow-update` (`SPARROW_DIR` picks the checkout, `../sparrow` by default) and commit
this directory with both lockfiles. The Go side takes Sparrow from its Go module, as before.
