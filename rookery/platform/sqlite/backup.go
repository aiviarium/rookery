package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	sqlblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
)

// BackupStore is a backup's view of a SQLite install: the blobs' records
// and files, and whether the install holds data a restore would replace.
//
// It opens the file beside a running server, without the server's process
// lock: SQLite lets a reader and the one writer share a WAL database, and
// the backup takes a consistent snapshot. Nothing here writes the
// database.
type BackupStore struct {
	db    *sql.DB
	blobs *blobs.Blobs
}

// OpenBackup opens the SQLite database at path for a backup, with bytes in
// the byte store and staging files in dir.
func OpenBackup(ctx context.Context, path, dir string, bytes bytestore.Store) (*BackupStore, error) {
	if path == "" {
		return nil, errors.New("sqlite: a database path is required")
	}
	q := url.Values{"_pragma": {"busy_timeout(5000)"}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	b, err := blobs.Open(blobs.Options{Storage: sqlblobs.Storage{DB: db}, Bytes: bytes, Dir: dir})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &BackupStore{db: db, blobs: b}, nil
}

// List answers every blob's record, oldest first.
func (s *BackupStore) List(ctx context.Context) ([]blobs.Blob, error) { return s.blobs.List(ctx) }

// Open reads a blob's bytes.
func (s *BackupStore) Open(b blobs.Blob, offset, length uint64) (io.ReadCloser, uint64, error) {
	return s.blobs.Open(b, offset, length)
}

// Restore writes a blob's file back by its SHA-256.
func (s *BackupStore) Restore(sum []byte, r io.Reader) error { return s.blobs.Restore(sum, r) }

// HasData reports whether the install holds data a restore would replace:
// an entity or a blob. Apps declare their collections at every start, so a
// declaration is not data.
func (s *BackupStore) HasData(ctx context.Context) (bool, error) {
	var has int64
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entities)
		OR EXISTS (SELECT 1 FROM blobs)`).Scan(&has)
	if noTable(err) {
		return false, nil
	}
	return has != 0, err
}

// Schema is the newest migration the database has; 0 before any.
func (s *BackupStore) Schema(ctx context.Context) (int, error) {
	var v int64
	err := s.db.QueryRowContext(ctx, "SELECT coalesce(max(version), 0) FROM schema_migrations").Scan(&v)
	if noTable(err) {
		return 0, nil
	}
	return int(v), err
}

// Close closes the database.
func (s *BackupStore) Close() { _ = s.db.Close() }

// noTable reports SQLite's answer for a table the platform has not made yet.
func noTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}
