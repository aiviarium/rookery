package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/jobs"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/migrations"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/store"
)

func newKey(t *testing.T) *seal.Key {
	t.Helper()
	k, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// opening is one test's database: open closes the handle before it, as a
// server restart does, because SQLite lets one process use the file at a
// time (storage.backend.one_process).
type opening struct {
	mu  sync.Mutex
	key *seal.Key
	dir string
	at  *store.Store
}

func (o *opening) open(t *testing.T) *store.Store {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.at != nil {
		o.at.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := store.Open(ctx, store.Options{Path: filepath.Join(o.dir, "rookery.db"), Key: o.key, Synchronous: "off",
		Jobs: jobs.Options{Lease: 600 * time.Millisecond, Backoff: 20 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	o.at = s
	t.Cleanup(s.Close)
	return s
}

func TestFacilities(t *testing.T) {
	apitest.RunFacilities(t, func(t *testing.T) func() api.Facilities {
		o := &opening{key: newKey(t), dir: t.TempDir()}
		return func() api.Facilities { return o.open(t) }
	})
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	o := &opening{key: newKey(t), dir: t.TempDir()}
	s := o.open(t)
	t.Run("storage.backend.migrations_in_order", func(t *testing.T) {
		n, err := store.Migrate(ctx, s.Writer())
		if err != nil || n != 0 {
			t.Fatalf("a migrated database migrates again: %d %v", n, err)
		}
	})
	t.Run("storage.backend.newer_schema_refused", func(t *testing.T) {
		if _, err := s.Writer().ExecContext(ctx, "INSERT INTO schema_migrations (version, name, applied_at) VALUES (9999, 'future', 0)"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Migrate(ctx, s.Writer()); err == nil {
			t.Fatal("an unknown migration is accepted")
		}
	})
}

func TestOneProcess(t *testing.T) {
	t.Run("storage.backend.single_process_lock", func(t *testing.T) {
		ctx := context.Background()
		path := filepath.Join(t.TempDir(), "rookery.db")
		first, err := store.Open(ctx, store.Options{Path: path, Key: newKey(t)})
		if err != nil {
			t.Fatal(err)
		}
		defer first.Close()
		if _, err := store.Open(ctx, store.Options{Path: path, Key: newKey(t)}); err == nil {
			t.Fatal("a second handle on the same file opened")
		}
	})
	t.Run("storage.backend.one_process", func(t *testing.T) {
		ctx := context.Background()
		path := filepath.Join(t.TempDir(), "rookery.db")
		first, err := store.Open(ctx, store.Options{Path: path, Key: newKey(t)})
		if err != nil {
			t.Fatal(err)
		}
		first.Close()
		second, err := store.Open(ctx, store.Options{Path: path, Key: newKey(t)})
		if err != nil {
			t.Fatalf("after the first closed: %v", err)
		}
		second.Close()
	})
}

func TestWriter(t *testing.T) {
	t.Run("storage.backend.one_writer", func(t *testing.T) {
		s := sqlitetest.Store(t)
		if n := s.Writer().Stats().MaxOpenConnections; n != 1 {
			t.Fatalf("the writer has %d connections", n)
		}
	})
}

func TestSchema(t *testing.T) {
	ctx := context.Background()
	o := &opening{key: newKey(t), dir: t.TempDir()}
	s := o.open(t)
	var n int
	if err := s.Writer().QueryRowContext(ctx, "SELECT count(*) FROM groups WHERE name = 'admins' AND builtin").Scan(&n); err != nil || n != 1 {
		t.Fatalf("the admins group: %d %v", n, err)
	}
	var typ string
	if err := s.Writer().QueryRowContext(ctx, "SELECT typeof(created_at) FROM groups LIMIT 1").Scan(&typ); err != nil || typ != "integer" {
		t.Fatalf("a time is %q (%v)", typ, err)
	}
	_ = sql.ErrNoRows
}

// A database from before groups held members by principal keeps its
// memberships, and the built-in team kind of space is gone.
func TestGroupsMigrationKeepsMemberships(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rookery.db")
	db, err := sql.Open("sqlite-rookery", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(wal)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`)
	ms, err := migrations.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Name == "groups" {
			break
		}
		exec(m.SQL)
		exec("INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, 0)", m.Version, m.Name)
	}
	ada, bob := []byte{1: 1}, []byte{1: 2}
	exec("INSERT INTO users (id, principal, name, created_at) VALUES (?, 'user:ada', 'ada', 0), (?, 'user:bob', 'bob', 0)", ada, bob)
	exec("INSERT INTO groups (id, name, description, builtin, created_at) VALUES (?, 'ops', '', 0, 0)", []byte{1: 3})
	exec("INSERT INTO group_members (group_id, user_id) SELECT id, ? FROM groups WHERE name = 'admins'", ada)
	exec("INSERT INTO group_members (group_id, user_id) VALUES (?, ?), (?, ?)", []byte{1: 3}, ada, []byte{1: 3}, bob)
	teams := func() (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM space_kinds WHERE kind = 'team'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if teams() != 1 {
		t.Fatal("the team kind is not there to be removed")
	}
	if n, err := store.Migrate(ctx, db); err != nil || n < 1 {
		t.Fatalf("migrating: %d %v", n, err)
	}
	if teams() != 0 {
		t.Fatal("the team kind of space is still there")
	}
	db.Close()

	s, err := store.Open(ctx, store.Options{Path: path, Key: newKey(t), Synchronous: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, direct, err := s.Groups().Get(ctx, "group:ops"); err != nil || len(direct) != 2 || direct[0].Principal != "user:ada" || direct[1].Principal != "user:bob" {
		t.Fatalf("ops after the migration: %+v %v", direct, err)
	}
	if ok, err := s.Groups().IsAdmin(ctx, "user:ada", nil); err != nil || !ok {
		t.Fatalf("an administrator after the migration: %v %v", ok, err)
	}
	if ok, _ := s.Groups().IsAdmin(ctx, "user:bob", nil); ok {
		t.Fatal("bob became an administrator")
	}
}
