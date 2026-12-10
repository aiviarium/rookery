// Package sqlitetest gives each test a fresh SQLite database in its own
// temporary folder, migrated and empty (storage.conformance.fresh_backend).
package sqlitetest

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/store"
)

// DB is one test's database: its file and sealing key.
type DB struct {
	Path string
	Key  *seal.Key

	mu sync.Mutex
	at *store.Store
}

// New makes an empty database path and a key, and returns the handle
// factory. Opening again closes the handle before it, as a restart does;
// SQLite lets one process use a file at a time
// (storage.backend.one_process).
func New(t testing.TB) *DB {
	t.Helper()
	return &DB{Path: filepath.Join(t.TempDir(), "rookery.db"), Key: Key(t)}
}

// Key makes a new sealing key for a test.
func Key(t testing.TB) *seal.Key {
	t.Helper()
	k, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Open opens the database, closing the previous handle.
func (d *DB) Open(t testing.TB) *store.Store {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.at != nil {
		d.at.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := store.Open(ctx, store.Options{Path: d.Path, Key: d.Key, Synchronous: "off"})
	if err != nil {
		t.Fatal(err)
	}
	d.at = s
	t.Cleanup(s.Close)
	return s
}

// Store opens the database with a fresh key.
func Store(t testing.TB) *store.Store {
	t.Helper()
	return New(t).Open(t)
}
