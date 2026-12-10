package dbdump

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/config"
)

// recorded runs no command: it records it.
type recorded struct{ cmds []string }

func (r *recorded) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	r.cmds = append(r.cmds, strings.Join(append([]string{name}, args...), " "))
	return nil, nil
}

func TestCommands(t *testing.T) {
	ctx := context.Background()
	sys := &recorded{}
	db := Database{Container: "magpie-postgres", Name: "magpie"}
	if err := Dump(ctx, sys, db, "/tmp/out.dump"); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, sys, db, "/tmp/in.dump"); err != nil {
		t.Fatal(err)
	}
	want := "docker exec magpie-postgres pg_dump -U magpie -Fc -f /tmp/magpie-before.dump magpie|" +
		"docker cp magpie-postgres:/tmp/magpie-before.dump /tmp/out.dump|" +
		"docker exec magpie-postgres rm -f /tmp/magpie-before.dump|" +
		"docker cp /tmp/in.dump magpie-postgres:/tmp/magpie-before.dump|" +
		"docker exec magpie-postgres pg_restore -U magpie -d magpie --clean --if-exists --single-transaction /tmp/magpie-before.dump|" +
		"docker exec magpie-postgres rm -f /tmp/magpie-before.dump"
	if got := strings.Join(sys.cmds, "|"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestInsideNamesTheContainerFile(t *testing.T) {
	ctx := context.Background()
	sys := &recorded{}
	db := Database{Container: "magpie-postgres", Name: "magpie", Inside: "/tmp/magpie-backup-123.dump"}
	if err := Dump(ctx, sys, db, "/tmp/out.dump"); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, sys, db, "/tmp/in.dump"); err != nil {
		t.Fatal(err)
	}
	want := "docker exec magpie-postgres pg_dump -U magpie -Fc -f /tmp/magpie-backup-123.dump magpie|" +
		"docker cp magpie-postgres:/tmp/magpie-backup-123.dump /tmp/out.dump|" +
		"docker exec magpie-postgres rm -f /tmp/magpie-backup-123.dump|" +
		"docker cp /tmp/in.dump magpie-postgres:/tmp/magpie-backup-123.dump|" +
		"docker exec magpie-postgres pg_restore -U magpie -d magpie --clean --if-exists --single-transaction /tmp/magpie-backup-123.dump|" +
		"docker exec magpie-postgres rm -f /tmp/magpie-backup-123.dump"
	if got := strings.Join(sys.cmds, "|"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestURLCommandsKeepThePasswordOutOfArgv(t *testing.T) {
	ctx := context.Background()
	sys := &recorded{}
	db := Database{URL: "postgres://magpie:a-secret@127.0.0.1:5432/magpie?sslmode=disable"}
	t.Setenv("PGPASSWORD", "")
	if err := Dump(ctx, sys, db, "/tmp/out.dump"); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, sys, db, "/tmp/in.dump"); err != nil {
		t.Fatal(err)
	}
	want := "pg_dump -Fc -f /tmp/out.dump -d postgres://magpie@127.0.0.1:5432/magpie?sslmode=disable|" +
		"pg_restore -d postgres://magpie@127.0.0.1:5432/magpie?sslmode=disable --clean --if-exists --single-transaction /tmp/in.dump"
	got := strings.Join(sys.cmds, "|")
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if strings.Contains(got, "a-secret") {
		t.Fatal("the password is on a command line")
	}
	if v := os.Getenv("PGPASSWORD"); v != "" {
		t.Fatalf("the password stayed in the environment: %q", v)
	}
}

func TestOf(t *testing.T) {
	dir := t.TempDir()
	secrets := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(secrets, "database-url")
	if err := os.WriteFile(managed, []byte("postgres://magpie:pw@127.0.0.1/magpie"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &config.Server{DataDir: dir, Database: config.Database{URLFile: managed}}
	if got := Of(c, "postgres://x"); !got.Docker() || got.Container != "magpie-postgres" {
		t.Fatalf("the managed database: %+v", got)
	}
	other := filepath.Join(t.TempDir(), "db-url")
	if err := os.WriteFile(other, []byte("postgres://x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Database.URLFile = other
	if got := Of(c, "postgres://x"); got.Docker() || got.URL != "postgres://x" {
		t.Fatalf("another database: %+v", got)
	}
	if s := (Database{URL: "postgres://magpie:a-secret@127.0.0.1/magpie"}).String(); strings.Contains(s, "a-secret") {
		t.Fatalf("the password in the name: %s", s)
	}
}

// A SQLite database is dumped by VACUUM INTO, which is consistent while
// the server writes, and restored by replacing the file whole.
func TestSQLite(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "magpie.db")
	open := func() *sql.DB {
		db, err := sql.Open("sqlite", src)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	if _, err := db.ExecContext(ctx, "CREATE TABLE t (v TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO t VALUES ('kept')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(dir, "dump.db")
	if err := Dump(ctx, nil, Database{Path: src}, dump); err != nil {
		t.Fatal(err)
	}
	db = open()
	if _, err := db.ExecContext(ctx, "INSERT INTO t VALUES ('changed')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, nil, Database{Path: src}, dump); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	var n int
	var v string
	if err := db.QueryRowContext(ctx, "SELECT count(*), min(v) FROM t").Scan(&n, &v); err != nil {
		t.Fatal(err)
	}
	if n != 1 || v != "kept" {
		t.Fatalf("after the restore: %d %q", n, v)
	}
}
