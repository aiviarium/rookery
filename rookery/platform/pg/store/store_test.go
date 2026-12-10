package store_test

import (
	"github.com/aiviarium/rookery/rookery/platform/pg/migrations"

	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/jobs"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/platform/pg/store"
	"github.com/aiviarium/rookery/rookery/platform/seal"
)

func open(t *testing.T, url string, key *seal.Key) *store.Store {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := store.Open(ctx, store.Options{URL: url, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func newKey(t *testing.T) *seal.Key {
	k, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestFacilities(t *testing.T) {
	apitest.RunFacilities(t, func(t *testing.T) func() api.Facilities {
		url, key := pgtest.URL(t), newKey(t)
		return func() api.Facilities {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			s, err := store.Open(ctx, store.Options{URL: url, Key: key,
				Jobs: jobs.Options{Lease: 600 * time.Millisecond, Backoff: 20 * time.Millisecond}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			return s
		}
	})
}

func TestMigrateIsIdempotent(t *testing.T) {
	url := pgtest.URL(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	t.Run("storage.backend.migrations_in_order", func(t *testing.T) {
		n, err := store.Migrate(ctx, pool)
		if err != nil || n != 0 {
			t.Fatalf("a migrated database migrates again: %d %v", n, err)
		}
		ms, _ := migrations.Migrations()
		var have int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM rookery.schema_migrations").Scan(&have); err != nil || have != len(ms) {
			t.Fatalf("%d migrations recorded, want %d (%v)", have, len(ms), err)
		}
	})
	t.Run("storage.backend.newer_schema_refused", func(t *testing.T) {
		if _, err := pool.Exec(ctx, "INSERT INTO rookery.schema_migrations (version, name) VALUES (9999, 'future')"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Migrate(ctx, pool); err == nil {
			t.Fatal("an unknown migration is accepted")
		}
	})
}

// A second process cannot take a database this one holds. The Postgres
// store does not hold a process lock yet; SQLite does (storage.backend.one_process).
func TestOneProcess(t *testing.T) {
	t.Run("storage.backend.one_process", func(t *testing.T) {
		t.Skip("the pg store holds no process lock yet")
	})
}

func TestSecretsAreSealedAtRest(t *testing.T) {
	url, key := pgtest.URL(t), newKey(t)
	s := open(t, url, key)
	ctx := context.Background()
	link := api.SecretKey{Namespace: "rookery", Name: "link"}
	if err := s.Secrets().Set(ctx, link, []byte("plain-secret-value"), "node:rookery"); err != nil {
		t.Fatal(err)
	}
	var a []byte
	if err := s.Pool().QueryRow(ctx, "SELECT sealed FROM rookery.secrets").Scan(&a); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(a, []byte("plain")) {
		t.Fatal("a value is stored in the clear")
	}
	// Under another key nothing opens.
	other := open(t, url, newKey(t))
	if _, err := other.Secrets().Get(ctx, link); err == nil {
		t.Fatal("a secret opens under another key")
	}
	// A sealed value moved to another row does not open there.
	for _, k := range []api.SecretKey{{Namespace: "rookery", Name: "copy"}, {Namespace: "rookery", Name: "link", Owner: "user:ada"}, {Namespace: "notes", Name: "link"}} {
		if _, err := s.Pool().Exec(ctx, "INSERT INTO rookery.secrets (namespace, owner, name, sealed, updated_by) VALUES ($1, $2, $3, $4, '')",
			k.Namespace, k.Owner, k.Name, a); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Secrets().Get(ctx, k); err == nil {
			t.Fatalf("a sealed value copied to %+v opens", k)
		}
	}
	// A rename seals the value again under its new name.
	if err := s.Secrets().Rename(ctx, link, "link2", "node:rookery"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Secrets().Get(ctx, api.SecretKey{Namespace: "rookery", Name: "link2"}); err != nil || string(v) != "plain-secret-value" {
		t.Fatalf("after a rename: %q %v", v, err)
	}
}

// A person's picture is a blob; when the blob goes, so does the picture.
func TestAvatars(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := open(t, pgtest.URL(t), newKey(t))
	u, err := s.Users().Seen(ctx, "user:ada")
	if err != nil {
		t.Fatal(err)
	}
	blob := [16]byte{0x01, 0x90, 7}
	if _, err := s.Pool().Exec(ctx, "INSERT INTO rookery.blobs (id, sha256, size, content_type, name, created_by) VALUES ($1, '\\x00', 1, 'image/png', 'me.png', 'user:ada')", blob); err != nil {
		t.Fatal(err)
	}
	u, err = s.Users().SetProfile(ctx, u.ID, api.ProfileChange{Avatar: &blob})
	if err != nil || u.Avatar == nil || *u.Avatar != blob {
		t.Fatalf("set: %+v %v", u.Avatar, err)
	}
	if ok, err := s.Users().IsAvatar(ctx, blob); err != nil || !ok {
		t.Fatalf("is a picture: %v %v", ok, err)
	}
	if _, err := s.Pool().Exec(ctx, "DELETE FROM rookery.blobs WHERE id = $1", blob); err != nil {
		t.Fatal(err)
	}
	if u, err = s.Users().Get(ctx, u.ID); err != nil || u.Avatar != nil {
		t.Fatalf("after the blob went: %+v %v", u.Avatar, err)
	}
	if u, err = s.Users().SetProfile(ctx, u.ID, api.ProfileChange{Avatar: &[16]byte{}}); err != nil || u.Avatar != nil {
		t.Fatalf("taken away: %+v %v", u.Avatar, err)
	}
}

// The hosts, mesh and plugins are no longer kept here: their tables are gone.
func TestNoHostState(t *testing.T) {
	s := open(t, pgtest.URL(t), newKey(t))
	for _, name := range []string{"hosts", "hub_links", "hub_grants", "mesh_addresses", "mesh_certificates", "mesh_invites",
		"plugins", "plugin_interfaces", "web_keys"} {
		var n int
		if err := s.Pool().QueryRow(context.Background(),
			"SELECT count(*) FROM information_schema.tables WHERE table_schema = 'rookery' AND table_name = $1", name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("rookery.%s is still there", name)
		}
	}
}

// A database from before groups held members by principal keeps its
// memberships, and the built-in team kind of space is gone.
func TestGroupsMigrationKeepsMemberships(t *testing.T) {
	ctx := context.Background()
	url := pgtest.Empty(t)
	pool := pgtest.Pool(t, url)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// An empty database, migrated as far as the one before groups.
	exec(`CREATE SCHEMA rookery;
		CREATE TABLE rookery.schema_migrations (version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`)
	ms, err := migrations.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Name == "groups" {
			break
		}
		exec(m.SQL)
		exec("INSERT INTO rookery.schema_migrations (version, name) VALUES ($1, $2)", m.Version, m.Name)
	}
	ada, bob, ops := [16]byte{1: 1}, [16]byte{1: 2}, [16]byte{1: 3}
	exec("INSERT INTO rookery.users (id, principal, name) VALUES ($1, 'user:ada', 'ada'), ($2, 'user:bob', 'bob')", ada, bob)
	exec("INSERT INTO rookery.groups (id, name, description, builtin) VALUES ($1, 'ops', '', false)", ops)
	exec("INSERT INTO rookery.group_members (group_id, user_id) SELECT id, $1 FROM rookery.groups WHERE name = 'admins'", ada)
	exec("INSERT INTO rookery.group_members (group_id, user_id) VALUES ($1, $2), ($1, $3)", ops, ada, bob)
	teams := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM rookery.space_kinds WHERE kind = 'team'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if teams() != 1 {
		t.Fatal("the team kind is not there to be removed")
	}
	if n, err := store.Migrate(ctx, pool); err != nil || n < 1 {
		t.Fatalf("migrating: %d %v", n, err)
	}
	if teams() != 0 {
		t.Fatal("the team kind of space is still there")
	}

	s := open(t, url, newKey(t))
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
