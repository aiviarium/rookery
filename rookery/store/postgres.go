package store

import (
	"context"

	"github.com/aiviarium/rookery/rookery/platform/pg"
)

// What another process reads of a Postgres store, such as a restore's,
// without opening it as rookery serve does: no migration. The counterpart
// of file.go.

// PostgresVersion is the newest migration the database at url has; 0
// before any.
func PostgresVersion(ctx context.Context, url string) (int, error) {
	return pg.SchemaVersion(ctx, url)
}

// PostgresHasData reports whether the database at url holds a host, a hub
// link, an entity or a blob, which a restore refuses to replace unless it
// is forced.
func PostgresHasData(ctx context.Context, url string) (bool, error) {
	return pg.HasData(ctx, url, "rookery", hostsPrefix, linksPrefix)
}
