package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// FileVersion reads the migration version a state file has, without
// taking its lock: a restore reads the version of an archive's state
// before it puts it back.
func FileVersion(ctx context.Context, path string) (int, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v sql.NullInt64
	err = db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&v)
	if err != nil {
		if isMissingTable(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("state: reading %s's schema version: %w", path, err)
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// NewestVersion is the newest migration this program knows.
func NewestVersion() int {
	ms, err := Migrations()
	if err != nil || len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].Version
}

// HasData reports whether a state file holds a host or a hub link (a
// person who signed in), which a restore refuses to replace unless it is
// forced.
func HasData(ctx context.Context, path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	db, err := openReadOnly(path)
	if err != nil {
		return false, err
	}
	defer db.Close()
	for _, table := range []string{"hosts", "hub_links"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			if isMissingTable(err) {
				continue
			}
			return false, fmt.Errorf("state: looking for data in %s: %w", path, err)
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

// openReadOnly opens a state file without migrating it or taking its
// lock. A file that is not there is an empty state.
func openReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("state: " + path + " does not exist")
	}
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String())
	if err != nil {
		return nil, err
	}
	return db, nil
}

func isMissingTable(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "no such column"))
}
