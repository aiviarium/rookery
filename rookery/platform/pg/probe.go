package pg

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// What another process reads of a database without opening it as rookery
// serve does, which migrates it: the install checks that it answers, and a
// restore reads its schema and whether it holds data.

// connect opens one connection to the database at url, which the caller
// closes. The error never quotes the URL, which may hold a password.
func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	// The pool's settings in the URL are the pool's: pgxpool reads them.
	pc, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("the database's URL is not one Postgres reads")
	}
	cfg := pc.ConnConfig
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s on %s as %s: %w", cfg.Database, cfg.Host, cfg.User, err)
	}
	return c, nil
}

// Ping connects to the database at url and says why when it cannot.
func Ping(ctx context.Context, url string) error {
	c, err := connect(ctx, url)
	if err != nil {
		return err
	}
	return c.Close(ctx)
}

// SchemaVersion is the newest migration the database at url has; 0 before
// any.
func SchemaVersion(ctx context.Context, url string) (int, error) {
	c, err := connect(ctx, url)
	if err != nil {
		return 0, err
	}
	defer c.Close(ctx)
	var v int
	err = c.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM rookery.schema_migrations").Scan(&v)
	if noSchema(err) {
		return 0, nil
	}
	return v, err
}

// HasData reports whether the database at url holds an entity, a blob or a
// record of the namespace whose key starts with one of the prefixes: what a
// restore refuses to replace unless it is forced.
func HasData(ctx context.Context, url, namespace string, prefixes ...string) (bool, error) {
	c, err := connect(ctx, url)
	if err != nil {
		return false, err
	}
	defer c.Close(ctx)
	var has bool
	err = c.QueryRow(ctx, HasDataQuery(namespace, prefixes...)).Scan(&has)
	if noSchema(err) {
		return false, nil
	}
	return has, err
}

// SchemaQuery answers whether the database has the platform's schema, for
// a process that asks with psql: a restore that runs as root reaches a
// database on its Unix socket only as the account that is its role.
const SchemaQuery = `SELECT to_regclass('rookery.storage') IS NOT NULL`

// HasDataQuery is the statement of HasData, for a process that asks with
// psql once SchemaQuery answers true. The values are the caller's
// constants, written in as literals.
func HasDataQuery(namespace string, prefixes ...string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	ps := make([]string, len(prefixes))
	for i, p := range prefixes {
		ps[i] = quote(p)
	}
	return `SELECT EXISTS (SELECT 1 FROM rookery.storage s, unnest(ARRAY[` + strings.Join(ps, ", ") + `]::text[]) p WHERE s.namespace = ` + quote(namespace) + ` AND starts_with(s.key, p))
		OR EXISTS (SELECT 1 FROM rookery.entities) OR EXISTS (SELECT 1 FROM rookery.blobs)`
}
