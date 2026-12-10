package backup_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func openPostgres(t *testing.T, url string) *store.Store {
	t.Helper()
	o := storetest.Options(t, "")
	o.Postgres = url
	s, err := store.Open(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func hostNames(t *testing.T, s *store.Store) []string {
	t.Helper()
	page, err := s.Hosts().List(context.Background(), rk.HostQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range page.Hosts {
		names = append(names, h.Name)
	}
	return names
}

// A backup of a server on Postgres holds the database's dump, and a restore
// on a server on Postgres puts it in place of what the database holds: the
// hosts of the backup are back, and the others gone. It refuses a database
// that holds hosts unless forced, and an archive of the other kind of
// state. It runs with the real tools, in the pg lane's container.
func TestPostgresArchiveRestores(t *testing.T) {
	if os.Getenv("ROOKERY_TEST_PG_TOOLS") == "" {
		t.Skip("the real tools run in the pg lane's container")
	}
	ctx := context.Background()
	dir := t.TempDir()

	src := openPostgres(t, pgtest.URL(t))
	if _, err := src.Hosts().Create(ctx, rk.Host{Name: "studio", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "current")
	archive := filepath.Join(dir, "archive.tar.gz")
	if _, err := backup.Create(ctx, backup.Options{
		State:         src,
		ServerFile:    write(t, filepath.Join(current, "etc", "server.json"), `{"dataDir":"`+dir+`"}`),
		SecretKeyFile: write(t, filepath.Join(current, "secrets", "seal.key"), "seal-key"),
		BootstrapFile: write(t, filepath.Join(current, "secrets", "hub-bootstrap"), "bootstrap"),
		HubKeyFile:    write(t, filepath.Join(current, "hub", "selfsigned.key"), "hub-key"),
		Version:       "test",
	}, archive); err != nil {
		t.Fatal(err)
	}

	// Another server, whose database holds a host of its own.
	dstURL := pgtest.URL(t)
	dst := openPostgres(t, dstURL)
	if _, err := dst.Hosts().Create(ctx, rk.Host{Name: "anvil", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	dst.Close()
	other := filepath.Join(dir, "other")
	urlFile := write(t, filepath.Join(config.SecretsDir(other), "database-url"), dstURL)
	c := &config.Server{DataDir: other, SecretKeyFile: filepath.Join(config.SecretsDir(other), "seal.key"), Database: &config.Database{URLFile: urlFile}}
	write(t, c.SecretKeyFile, "old-seal")
	write(t, filepath.Join(other, "etc", "server.json"), "old-server-json")
	write(t, filepath.Join(config.HubDir(other), "selfsigned.key"), "old-hub-key")
	o := opts(c)
	o.NewestSchema = store.NewestVersion

	err := backup.Restore(ctx, o, archive)
	if err == nil || !strings.Contains(err.Error(), "holds hosts") {
		t.Fatalf("a database with hosts was restored over: %v", err)
	}
	o.Force = true
	if err := backup.Restore(ctx, o, archive); err != nil {
		t.Fatal(err)
	}
	if got := hostNames(t, openPostgres(t, dstURL)); len(got) != 1 || got[0] != "studio" {
		t.Fatalf("the restored database holds %v, want the backup's studio alone", got)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(other), "seal.key"))); got != "seal-key" {
		t.Fatalf("seal key %q", got)
	}
	// The credential of this install's database is its own: the archive
	// does not replace it.
	if got := string(must(t, urlFile)); got != dstURL {
		t.Fatalf("the database's URL file was replaced by %q", got)
	}

	// An archive of a SQLite server does not go into a Postgres one.
	sqlite := makeArchive(t, t.TempDir())
	if err := backup.Restore(ctx, o, sqlite); err == nil || !strings.Contains(err.Error(), "same kind") {
		t.Fatalf("a SQLite archive was restored on Postgres: %v", err)
	}
}
