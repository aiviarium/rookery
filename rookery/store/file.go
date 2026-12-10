package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/pg"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/migrations"
)

// What another process reads of a SQLite store, such as the upgrader's or
// a restore's, without opening it as rookery serve does: no lock, no
// migration.

// openFile opens the database at path to read it or snapshot it.
func openFile(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	q := url.Values{"_pragma": {"busy_timeout(10000)"}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: opening %s: %w", path, err)
	}
	return db, nil
}

func noTable(err error) bool { return err != nil && strings.Contains(err.Error(), "no such table") }

// FileVersion is the newest migration a SQLite store at path has; 0 before
// any.
func FileVersion(ctx context.Context, path string) (int, error) {
	db, err := openFile(ctx, path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v int64
	err = db.QueryRowContext(ctx, "SELECT coalesce(max(version), 0) FROM schema_migrations").Scan(&v)
	if noTable(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("store: reading %s's schema version: %w", path, err)
	}
	return int(v), nil
}

// NewestVersion is the newest migration of a backend, BackendSQLite or
// BackendPostgres, that this program knows: a backup made with a newer one
// is refused. The backends number their migrations apart.
func NewestVersion(backend string) int {
	if backend == BackendPostgres {
		return pg.NewestSchema()
	}
	ms, err := migrations.All()
	if err != nil || len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].Version
}

// HasData reports whether a SQLite store at path holds a host, a hub link,
// an entity or a blob, which a restore refuses to replace unless it is
// forced.
func HasData(ctx context.Context, path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	db, err := openFile(ctx, path)
	if err != nil {
		return false, err
	}
	defer db.Close()
	var has int64
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM storage WHERE namespace = 'rookery'
			AND (substr(key, 1, ?) = ? OR substr(key, 1, ?) = ?))
		OR EXISTS (SELECT 1 FROM entities) OR EXISTS (SELECT 1 FROM blobs)`,
		len(hostsPrefix), hostsPrefix, len(linksPrefix), linksPrefix).Scan(&has)
	if noTable(err) {
		return false, nil
	}
	return has != 0, err
}

// SnapshotFile writes a consistent copy of the SQLite store at path to out,
// a new file with mode 0600, while rookery serve goes on writing it.
func SnapshotFile(ctx context.Context, path, out string) error {
	db, err := openFile(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", out); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return os.Chmod(out, 0o600)
}
