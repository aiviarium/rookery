# vendor/sparrow

Sparrow's protocol package, `@aiviarium/sparrow`, packed from a Sparrow commit (`SOURCE` says which; it lists the
client package too, which Rookery doesn't keep).

The SDK and `host/` install this tarball, so nothing in Rookery reads a Sparrow checkout. To move to a newer
Sparrow, run `make sparrow-update` (`SPARROW_DIR` picks the checkout, `../sparrow` by default) and commit this
directory with `bun.lock`. The Go side takes Sparrow from its Go module, as before.
