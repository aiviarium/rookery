package upgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// An upgrade keeps a dump of a server on Postgres before it switches
// programs, and when the new program does not come up puts the database
// back as the dump had it, with rookery serve stopped: the new program's
// migrations are gone with it. It runs with the real tools, in the pg lane's
// container.
func TestARollbackRestoresTheDatabase(t *testing.T) {
	if os.Getenv("ROOKERY_TEST_PG_TOOLS") == "" {
		t.Skip("the real tools run in the pg lane's container")
	}
	ctx := context.Background()
	w := newWorld(t)
	url := pgtest.URL(t)
	data := t.TempDir()
	urlFile := filepath.Join(data, "secrets", "database-url")
	if err := os.MkdirAll(filepath.Dir(urlFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(urlFile, []byte(url+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.l.ServerFile, []byte(`{"dataDir":"`+data+`","database":{"urlFile":"`+urlFile+`"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	o := storetest.Options(t, "")
	o.Postgres = url
	s, err := store.Open(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	pool := pgtest.Pool(t, url)
	up := w.options(Request{})
	up.Refresh = func(ctx context.Context) error {
		// The new program migrates the database past what the old one reads.
		_, err := pool.Exec(ctx, "DELETE FROM rookery.storage; CREATE SCHEMA migrated")
		return errors.Join(err, errors.New("the new program does not come up"))
	}
	st, err := Apply(ctx, up)
	if err != nil || st.State != RolledBack {
		t.Fatalf("%+v %v", st, err)
	}
	if fi, err := os.Stat(dumpBefore(w.l)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the kept dump: %v %v", fi, err)
	}
	if !contains(w.sys.commands(), "stop "+install.ServeUnit) {
		t.Fatalf("rookery serve was not stopped before the database went back: %v", w.sys.commands())
	}
	back, err := store.Open(ctx, o)
	if err != nil {
		t.Fatalf("the restored database does not open: %v", err)
	}
	defer back.Close()
	if page, err := back.Hosts().List(ctx, rk.HostQuery{}); err != nil || len(page.Hosts) != 1 {
		t.Fatalf("hosts: %+v %v", page, err)
	}
	var migrated bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = 'migrated')").Scan(&migrated); err != nil || migrated {
		t.Fatalf("the new program's schema stays: %v %v", migrated, err)
	}
}
