package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
)

// Snapshot writes a consistent copy of the database to out, a new file
// with mode 0600, while the store goes on writing: VACUUM INTO reads one
// point in time on a connection of its own, which the writer never blocks.
// The store's readers can't do it: they are query-only, which VACUUM INTO
// counts as a write.
func (s *Store) Snapshot(ctx context.Context, out string) error {
	return Snapshot(ctx, s.o.Path, out)
}

// Snapshot does the same for the database at path from another process,
// such as the upgrader's. It takes no lock: the file belongs to rookery
// serve, and a snapshot does not disturb it. It never creates or migrates
// the database.
func Snapshot(ctx context.Context, path, out string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	db, err := sql.Open("sqlite3", "file:"+dsnPath(path)+"?mode=rw&_pragma=busy_timeout(10000)")
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	defer db.Close()
	return vacuumInto(ctx, db, out)
}

func vacuumInto(ctx context.Context, db *sql.DB, out string) error {
	// VACUUM INTO takes a new or an empty file, which is made here so that
	// its mode is 0600.
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("state: snapshot: %w", err)
	}
	_ = f.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", out); err != nil {
		return errors.Join(fmt.Errorf("state: snapshot: %w", err), os.Remove(out))
	}
	return nil
}
