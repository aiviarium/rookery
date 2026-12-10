package dbdump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

// tools puts fake pg_dump, pg_restore and psql first on PATH. Each
// records its arguments in log, and the files the scripts name read the
// password file the way libpq does.
func tools(t *testing.T, pgDump, pgRestore, psql string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	for name, body := range map[string]string{"pg_dump": pgDump, "pg_restore": pgRestore, "psql": psql} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n" +
			"for a; do case $a in *passfile=*) f=${a##*passfile=}; f=${f%%&*}; f=$(printf %s \"$f\" | sed 's|%2F|/|g'); cat \"$f\" >> '" + log + "'; echo \"$f\" > '" + dir + "/passfile'; esac; done\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A dump is the tool's output in a new private file, and the password
// reaches the tool in a file that is gone afterwards, never on its command
// line, in the error or in a URL pgx alone reads.
func TestDumpKeepsThePasswordOffTheCommandLine(t *testing.T) {
	log := tools(t, "echo DUMP", "", "")
	out := filepath.Join(t.TempDir(), "store.dump")
	d := Database{URL: "postgres://rookery:p%3Aw%5Cd@db.example.test:5432/rookery?sslmode=disable&pool_max_conns=2", Dir: t.TempDir()}
	if err := Dump(context.Background(), d, out); err != nil {
		t.Fatal(err)
	}
	if got := read(t, out); got != "DUMP\n" {
		t.Fatalf("the dump holds %q", got)
	}
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the dump's mode: %v %v", fi, err)
	}
	l := read(t, log)
	if !strings.Contains(l, "--format=custom") || !strings.Contains(l, "--dbname=postgres://rookery@db.example.test:5432/rookery?") {
		t.Fatalf("the tool was run as %q", l)
	}
	if strings.Contains(strings.SplitN(l, "\n", 2)[0], "p:w") || strings.Contains(l, "pool_max_conns") {
		t.Fatalf("the command line carries the password or pgx's settings: %q", l)
	}
	if !strings.Contains(l, `*:*:*:*:p\:w\\d`) {
		t.Fatalf("the password file holds %q", l)
	}
	if _, err := os.Stat(strings.TrimSpace(read(t, filepath.Join(filepath.Dir(log), "passfile")))); !os.IsNotExist(err) {
		t.Fatalf("the password file stays: %v", err)
	}
}

// A dump that fails leaves no file, and the error names the database
// without its password.
func TestFailedDumpLeavesNothing(t *testing.T) {
	tools(t, "echo 'pg_dump: server is down' >&2; exit 1", "", "")
	out := filepath.Join(t.TempDir(), "store.dump")
	err := Dump(context.Background(), Database{URL: "postgres://rookery:secret-word@db.example.test/rookery", Dir: t.TempDir()}, out)
	if err == nil || !strings.Contains(err.Error(), "server is down") || strings.Contains(err.Error(), "secret-word") {
		t.Fatalf("the error: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("a failed dump left %s: %v", out, err)
	}
}

// A restore drops what the database holds and loads the dump's script in
// one transaction that commits only after pg_restore ended well.
func TestRestoreCommitsOnlyAWholeScript(t *testing.T) {
	loaded := filepath.Join(t.TempDir(), "loaded")
	tools(t, "", "echo 'CREATE TABLE t ();'", "cat > '"+loaded+"'")
	dump := filepath.Join(t.TempDir(), "store.dump")
	if err := os.WriteFile(dump, []byte("PGDMP"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), Database{URL: "postgres://rookery@/rookery?host=/run/test"}, dump); err != nil {
		t.Fatal(err)
	}
	got := read(t, loaded)
	if !strings.HasPrefix(got, "BEGIN;\nDO $$") || !strings.Contains(got, "CREATE TABLE t ();") || !strings.HasSuffix(got, "COMMIT;\n") {
		t.Fatalf("psql ran %q", got)
	}

	// pg_restore stops halfway: nothing commits, and the error says why.
	tools(t, "", "echo 'CREATE TABLE t ();'; echo 'pg_restore: the dump is cut short' >&2; exit 1", "cat > '"+loaded+"'")
	err := Restore(context.Background(), Database{URL: "postgres://rookery@/rookery?host=/run/test"}, dump)
	if err == nil || !strings.Contains(err.Error(), "cut short") {
		t.Fatalf("the error: %v", err)
	}
	if got := read(t, loaded); strings.Contains(got, "COMMIT") {
		t.Fatalf("a cut dump was committed: %q", got)
	}
}

// With the real tools, in the container of the pg lane (the tools must be
// of the server's major release): a restore puts back what the dump holds
// and takes away what came after, schemas an app made included.
func TestDumpAndRestoreADatabase(t *testing.T) {
	if os.Getenv("ROOKERY_TEST_PG_TOOLS") == "" {
		t.Skip("the real tools run in the pg lane's container")
	}
	url := pgtest.URL(t)
	// pgx's pool setting is not a libpq one: the tool gets the URL without it.
	d := Database{URL: url, Dir: t.TempDir()}
	ctx := context.Background()
	conn := pgtest.Pool(t, url)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec("CREATE SCHEMA app_a; CREATE TABLE app_a.notes (body text); INSERT INTO app_a.notes VALUES ('one'), ('two')")
	dump := filepath.Join(t.TempDir(), "store.dump")
	if err := Dump(ctx, d, dump); err != nil {
		t.Fatal(err)
	}

	exec("INSERT INTO app_a.notes VALUES ('three'); CREATE SCHEMA app_b; CREATE TABLE app_b.later (x int)")
	if err := Restore(ctx, d, dump); err != nil {
		t.Fatal(err)
	}
	if n := count("app_a.notes"); n != 2 {
		t.Fatalf("the restored table holds %d rows, want the 2 of the dump", n)
	}
	if out, err := Query(ctx, d, "SELECT count(*) FROM app_a.notes"); err != nil || out != "2" {
		t.Fatalf("psql answers %q, %v for the 2 rows", out, err)
	}
	var later bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = 'app_b')").Scan(&later); err != nil || later {
		t.Fatalf("a schema made after the dump stays: %v %v", later, err)
	}
	if n := count("rookery.schema_migrations"); n == 0 {
		t.Fatal("the platform's migrations are gone")
	}

	// A dump that does not load changes nothing.
	exec("INSERT INTO app_a.notes VALUES ('four')")
	bad := filepath.Join(t.TempDir(), "bad.dump")
	if err := os.WriteFile(bad, []byte("not a dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, d, bad); err == nil {
		t.Fatal("a file that is not a dump was restored")
	}
	if n := count("app_a.notes"); n != 3 {
		t.Fatalf("a failed restore left %d rows, want the 3 it found", n)
	}
}
