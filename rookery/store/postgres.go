package store

import (
	"context"

	"github.com/aiviarium/rookery/rookery/dbdump"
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

// PostgresHasDataAs is PostgresHasData asked with psql as dbdump's tools ask:
// as the account that is the database's role, for a restore that runs as
// root on a database on its Unix socket.
func PostgresHasDataAs(ctx context.Context, d dbdump.Database) (bool, error) {
	if out, err := dbdump.Query(ctx, d, pg.SchemaQuery); err != nil || out != "t" {
		return false, err
	}
	out, err := dbdump.Query(ctx, d, pg.HasDataQuery("rookery", hostsPrefix, linksPrefix))
	return out == "t", err
}
