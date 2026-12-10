// Package dbdump dumps and restores the database Magpie runs in: the
// Postgres the install runs in Docker or reaches by its URL, or the SQLite
// file of a light install. The upgrader keeps a dump before an upgrade, and
// a backup puts one in its archive.
package dbdump

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/aiviarium/rookery/rookery/platform/config"
	"github.com/aiviarium/rookery/rookery/platform/install"
)

// Database is where Magpie's Postgres is: the one the install runs in
// Docker, when Container and Name are set, or one elsewhere at URL.
type Database struct {
	// Container and Name are the Postgres Magpie runs in Docker, and the
	// database and role in it.
	Container, Name string
	// URL reaches a Postgres elsewhere, with its password.
	URL string
	// Path is a SQLite database file.
	Path string
	// Inside is the dump's file in the container; empty is the
	// upgrader's name. A backup names one of its own, so the two cannot
	// collide.
	Inside string
}

// Managed is the database of server.json when the install runs it in
// Docker: its URL is the install's own secret file.
func Managed(serverFile string) *Database {
	c, err := config.ReadServer(serverFile)
	if err != nil || c.Database.URLFile != filepath.Join(c.DataDir, "secrets", install.DatabaseURLFile) {
		return nil
	}
	return &Database{Container: install.PostgresName, Name: install.DatabaseName}
}

// Of is the database of an install whose URL, read from server.json's
// urlFile, is url: the Docker one when the install runs it, else url.
func Of(c *config.Server, url string) Database {
	if c.Database.URLFile == filepath.Join(c.DataDir, "secrets", install.DatabaseURLFile) {
		return Database{Container: install.PostgresName, Name: install.DatabaseName}
	}
	return Database{URL: url}
}

// Docker reports whether Magpie runs the database in Docker.
func (d Database) Docker() bool { return d.Container != "" }

// SQLite reports whether the database is a SQLite file.
func (d Database) SQLite() bool { return d.Path != "" }

// String names the database without its password.
func (d Database) String() string {
	if d.SQLite() {
		return "the SQLite database at " + d.Path
	}
	if d.Docker() {
		return "the Postgres in " + d.Container
	}
	if u, err := url.Parse(d.URL); err == nil {
		u.User = nil
		return "the Postgres at " + u.String()
	}
	return "the Postgres"
}

// Dump writes the database to path: pg_dump's custom format, or a SQLite
// copy made by VACUUM INTO, which is consistent while the server writes.
func Dump(ctx context.Context, sys install.System, d Database, path string) error {
	if d.SQLite() {
		return dumpSQLite(ctx, d.Path, path)
	}
	if d.Docker() {
		return dumpDocker(ctx, sys, d, path)
	}
	return dumpURL(ctx, sys, d.URL, path)
}

// Restore puts the dump at path back, replacing what the database has.
func Restore(ctx context.Context, sys install.System, d Database, path string) error {
	if d.SQLite() {
		return restoreSQLite(d.Path, path)
	}
	if d.Docker() {
		return restoreDocker(ctx, sys, d, path)
	}
	return restoreURL(ctx, sys, d.URL, path)
}

// dumpSQLite writes a copy of the database at src to path. The target must
// not exist, so a stale file is removed first.
func dumpSQLite(ctx context.Context, src, path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	q := url.Values{"_pragma": {"busy_timeout(5000)"}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: src}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("dumping the database: %w", err)
	}
	return nil
}

// restoreSQLite puts the dump at src in place of the database at dst. The
// server is stopped: the file is replaced whole, and the journal files of
// the database it replaces go, so SQLite does not replay them over it.
func restoreSQLite(dst, src string) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".magpie-restore-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	in, err := os.Open(src)
	if err != nil {
		f.Close()
		return err
	}
	_, err = io.Copy(f, in)
	cerr := in.Close()
	if err == nil {
		err = cerr
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(dst + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Rename(tmp, dst)
}

// inside is where the upgrader's dump waits in the container.
const inside = "/tmp/magpie-before.dump"

// dumpName is the dump's file in the container.
func (d Database) dumpName() string {
	if d.Inside != "" {
		return d.Inside
	}
	return inside
}

// dumpDocker writes the container's database into path, as the upgrader
// kept it before an upgrade, and removes the container's copy.
func dumpDocker(ctx context.Context, sys install.System, d Database, path string) error {
	name := d.dumpName()
	if _, err := sys.Run(ctx, nil, "docker", "exec", d.Container, "pg_dump", "-U", d.Name, "-Fc", "-f", name, d.Name); err != nil {
		return fmt.Errorf("dumping the database: %w", err)
	}
	if _, err := sys.Run(ctx, nil, "docker", "cp", d.Container+":"+name, path); err != nil {
		return fmt.Errorf("copying the database's dump out: %w", err)
	}
	// A whole copy of the database does not stay in the container's /tmp.
	_, _ = sys.Run(ctx, nil, "docker", "exec", d.Container, "rm", "-f", name)
	return nil
}

// restoreDocker puts path back into the container's database, with magpie
// serve stopped, and removes the container's copy.
func restoreDocker(ctx context.Context, sys install.System, d Database, path string) error {
	name := d.dumpName()
	if _, err := sys.Run(ctx, nil, "docker", "cp", path, d.Container+":"+name); err != nil {
		return fmt.Errorf("copying the dump in: %w", err)
	}
	_, err := sys.Run(ctx, nil, "docker", "exec", d.Container, "pg_restore", "-U", d.Name, "-d", d.Name, "--clean", "--if-exists",
		"--single-transaction", name)
	_, _ = sys.Run(context.WithoutCancel(ctx), nil, "docker", "exec", d.Container, "rm", "-f", name)
	if err != nil {
		return fmt.Errorf("restoring the database: %w", err)
	}
	return nil
}

// dumpURL writes the database at raw into path with pg_dump.
func dumpURL(ctx context.Context, sys install.System, raw, path string) error {
	dsn, restore, err := noPassword(raw)
	if err != nil {
		return err
	}
	defer restore()
	if _, err := sys.Run(ctx, nil, "pg_dump", "-Fc", "-f", path, "-d", dsn); err != nil {
		return fmt.Errorf("dumping the database: %w", err)
	}
	return nil
}

// restoreURL puts the dump at path back with pg_restore.
func restoreURL(ctx context.Context, sys install.System, raw, path string) error {
	dsn, restore, err := noPassword(raw)
	if err != nil {
		return err
	}
	defer restore()
	if _, err := sys.Run(ctx, nil, "pg_restore", "-d", dsn, "--clean", "--if-exists", "--single-transaction", path); err != nil {
		return fmt.Errorf("restoring the database: %w", err)
	}
	return nil
}

// noPassword takes the password out of a URL, so it is not on a command
// line, and puts it where libpq reads it from the environment. The
// returned function puts the environment back.
func noPassword(raw string) (string, func(), error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", func() {}, fmt.Errorf("the database URL: %w", err)
	}
	pw, has := u.User.Password()
	if !has {
		return u.String(), func() {}, nil
	}
	u.User = url.User(u.User.Username())
	old, had := os.LookupEnv("PGPASSWORD")
	_ = os.Setenv("PGPASSWORD", pw)
	return u.String(), func() {
		if had {
			_ = os.Setenv("PGPASSWORD", old)
		} else {
			_ = os.Unsetenv("PGPASSWORD")
		}
	}, nil
}
